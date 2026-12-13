//go:build linux

package grpc

import (
	"context"
	stderrors "errors"
	"net"
	"net/netip"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"golang.org/x/sys/unix"
	native "google.golang.org/grpc"
	"google.golang.org/grpc/backoff"
	"google.golang.org/grpc/resolver"

	"git.tatikoma.dev/corpix/atlas/errors"
	atlasnet "git.tatikoma.dev/corpix/atlas/net"
)

type namespaceNetwork struct {
	mu      sync.Mutex
	handle  atlasnet.NsHandle
	stopped bool
	dials   sync.WaitGroup
}

func captureNetwork() (*namespaceNetwork, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	handle, err := atlasnet.GetNs()
	if err != nil {
		return nil, err
	}
	if handle.Equal(atlasnet.RootNs()) {
		return nil, handle.Close()
	}
	return &namespaceNetwork{handle: handle}, nil
}

func (n *namespaceNetwork) stop() {
	if n != nil {
		n.mu.Lock()
		n.stopped = true
		n.mu.Unlock()
	}
}

func (n *namespaceNetwork) close() error {
	if n == nil {
		return nil
	}
	n.mu.Lock()
	n.stopped = true
	err := n.handle.Close()
	n.mu.Unlock()
	// No new duplication can begin after stop. The native ClientConn has
	// already canceled socket work, so join the short-lived FD owners.
	n.dials.Wait()
	return err
}

func (n *namespaceNetwork) duplicate() (atlasnet.NsHandle, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.stopped {
		return -1, net.ErrClosed
	}
	fd, err := unix.FcntlInt(uintptr(n.handle), unix.F_DUPFD_CLOEXEC, 0)
	if err == nil {
		n.dials.Add(1)
	}
	return atlasnet.NsHandle(fd), err
}

func (n *namespaceNetwork) validateTarget(target string, builders []resolver.Builder) error {
	if n == nil {
		return nil
	}
	parsed, err := url.Parse(target)
	if err == nil && parsed.Scheme != "" {
		switch parsed.Scheme {
		case "dns", "passthrough", "unix", "unix-abstract":
		default:
			configured := slices.ContainsFunc(builders, func(b resolver.Builder) bool { return b.Scheme() == parsed.Scheme })
			if !configured && (resolver.Get(parsed.Scheme) != nil || strings.Contains(target, "://")) {
				return errors.Errorf("resolver %q requires an explicitly namespace-aware builder", parsed.Scheme)
			}
		}
	}
	return nil
}

var nativeNamespaceBuilders = []resolver.Builder{
	resolver.Get("passthrough"), resolver.Get("unix"), resolver.Get("unix-abstract"),
}

func (n *namespaceNetwork) builders(configured []resolver.Builder) []resolver.Builder {
	if n == nil {
		return configured
	}
	// Native builders keep their address and authority semantics even when a
	// process has replaced a global registration for one of these schemes.
	builders := []resolver.Builder{namespaceDNS{network: n}}
	builders = append(builders, nativeNamespaceBuilders...)
	return append(builders, configured...)
}

func (n *namespaceNetwork) socketDialer(options []native.DialOption) []native.DialOption {
	if n != nil {
		return append(options, native.WithContextDialer(n.dial))
	}
	return options
}

func (n *namespaceNetwork) dial(ctx context.Context, address string) (net.Conn, error) {
	switch {
	case strings.HasPrefix(address, "unix://"):
		return n.dialSocket(ctx, "unix", strings.TrimPrefix(address, "unix://"))
	case strings.HasPrefix(address, "unix:"):
		return n.dialSocket(ctx, "unix", strings.TrimPrefix(address, "unix:"))
	case strings.HasPrefix(address, "\x00") || strings.HasPrefix(address, "@"):
		return n.dialSocket(ctx, "unix", address)
	}
	if _, err := netip.ParseAddrPort(address); err == nil {
		return n.dialSocket(ctx, "tcp", address)
	}
	// Passthrough may leave name resolution to the transport dialer. The Go
	// dialer can race address families; its ControlContext is too late to
	// enter the namespace. Resolve first, and enter for each numeric dial.
	dns := n.resolver("")
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	portNumber, err := strconv.ParseUint(port, 10, 16)
	if err != nil {
		return nil, errors.New("namespace dial requires a numeric port")
	}
	addresses, err := dns.LookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, err
	}
	var dialErr error
	for _, ip := range addresses {
		conn, err := n.dialSocket(ctx, "tcp", netip.AddrPortFrom(ip, uint16(portNumber)).String())
		if err == nil {
			return conn, nil
		}
		dialErr = stderrors.Join(dialErr, err)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	if dialErr == nil {
		dialErr = errors.New("name resolved to no addresses")
	}
	return nil, dialErr
}

func (n *namespaceNetwork) dialSocket(ctx context.Context, network, address string) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if network != "unix" {
		ip, err := netip.ParseAddrPort(address)
		if err != nil {
			return nil, errors.Wrap(err, "namespace socket requires a numeric address")
		}
		if network == "tcp" || network == "udp" {
			if ip.Addr().Unmap().Is4() {
				network += "4"
			} else {
				network += "6"
			}
			address = netip.AddrPortFrom(ip.Addr().Unmap(), ip.Port()).String()
		}
	}
	handle, err := n.duplicate()
	if err != nil {
		return nil, err
	}
	defer n.dials.Done()
	defer handle.Close()
	var conn net.Conn
	var dialErr error
	err = atlasnet.WithNs(handle, func() error {
		dialer := net.Dialer{FallbackDelay: -1}
		conn, dialErr = dialer.DialContext(ctx, network, address)
		return nil
	})
	if err != nil || dialErr != nil || ctx.Err() != nil {
		if conn != nil {
			_ = conn.Close()
		}
		return nil, stderrors.Join(err, dialErr, ctx.Err())
	}
	return conn, nil
}

func (n *namespaceNetwork) resolver(server string) *net.Resolver {
	return &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, address string) (net.Conn, error) {
		if server != "" {
			address = server
		}
		return n.dialSocket(ctx, network, address)
	}}
}

type namespaceDNS struct{ network *namespaceNetwork }

func (namespaceDNS) Scheme() string { return "dns" }

func (b namespaceDNS) Build(target resolver.Target, cc resolver.ClientConn, _ resolver.BuildOptions) (resolver.Resolver, error) {
	host, port, err := splitEndpoint(target.Endpoint(), "443")
	if err != nil {
		return nil, err
	}
	var server string
	if target.URL.Host != "" {
		name, port, err := splitEndpoint(target.URL.Host, "53")
		if err != nil {
			return nil, err
		}
		ip, err := netip.ParseAddr(name)
		if err != nil {
			return nil, errors.New("namespace DNS authority must be a literal IP")
		}
		server = net.JoinHostPort(ip.String(), port)
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := &dnsResolver{cancel: cancel, refresh: make(chan struct{}, 1), done: make(chan struct{})}
	go r.run(ctx, b.network.resolver(server), host, port, cc)
	return r, nil
}

func splitEndpoint(address, defaultPort string) (host, port string, err error) {
	if ip, err := netip.ParseAddr(strings.TrimSuffix(strings.TrimPrefix(address, "["), "]")); err == nil {
		return ip.String(), defaultPort, nil
	}
	host, port, err = net.SplitHostPort(address)
	if err != nil && !strings.ContainsAny(address, "[]:") {
		host, port, err = address, defaultPort, nil
	}
	if err != nil || host == "" {
		return "", "", errors.New("invalid namespace DNS address")
	}
	if port == "" {
		port = defaultPort
	}
	if _, err := strconv.ParseUint(port, 10, 16); err != nil {
		return "", "", errors.New("namespace DNS requires a numeric port")
	}
	return host, port, nil
}

type dnsResolver struct {
	cancel  context.CancelFunc
	refresh chan struct{}
	done    chan struct{}
}

func (r *dnsResolver) ResolveNow(resolver.ResolveNowOptions) {
	select {
	case r.refresh <- struct{}{}:
	default:
	}
}

func (r *dnsResolver) Close() {
	r.cancel()
	<-r.done
}

func (r *dnsResolver) run(ctx context.Context, dns *net.Resolver, host, port string, cc resolver.ClientConn) {
	defer close(r.done)
	delay := backoff.DefaultConfig.BaseDelay
	for ctx.Err() == nil {
		lookupCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		ips, err := dns.LookupNetIP(lookupCtx, "ip", host)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			addresses := make([]resolver.Address, 0, len(ips))
			for _, ip := range ips {
				addresses = append(addresses, resolver.Address{Addr: net.JoinHostPort(ip.String(), port)})
			}
			err = cc.UpdateState(resolver.State{Addresses: addresses})
		} else {
			cc.ReportError(err)
		}
		if err == nil {
			select {
			case <-ctx.Done():
				return
			case <-r.refresh:
			}
			delay = backoff.DefaultConfig.BaseDelay
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		if err != nil {
			delay = min(2*delay, backoff.DefaultConfig.MaxDelay)
		}
	}
}
