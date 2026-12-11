package net

import (
	"context"
	"strconv"
	"sync/atomic"
	"time"

	"golang.org/x/net/icmp"

	"git.tatikoma.dev/corpix/atlas/errors"
)

const (
	networkFallbackDelay       = 300 * time.Millisecond
	networkMinimumDialDuration = 2 * time.Second
)

type DialNetwork string

const (
	NetworkTCP  DialNetwork = "tcp"
	NetworkTCP4 DialNetwork = "tcp4"
	NetworkTCP6 DialNetwork = "tcp6"
	NetworkUDP  DialNetwork = "udp"
	NetworkUDP4 DialNetwork = "udp4"
	NetworkUDP6 DialNetwork = "udp6"
)

func (d DialNetwork) String() string { return string(d) }

func (d DialNetwork) accepts(address Address) bool {
	switch d {
	case NetworkTCP, NetworkUDP:
		return true
	case NetworkTCP4, NetworkUDP4:
		return address.Is4()
	case NetworkTCP6, NetworkUDP6:
		return address.Is6() && !address.Is4In6()
	default:
		return false
	}
}

func (d DialNetwork) forAddress(address Address) DialNetwork {
	switch d {
	case NetworkTCP:
		if address.Is4() {
			return NetworkTCP4
		}
		return NetworkTCP6
	case NetworkUDP:
		if address.Is4() {
			return NetworkUDP4
		}
		return NetworkUDP6
	default:
		return d
	}
}

func (d DialNetwork) udp() bool {
	switch d {
	case NetworkUDP, NetworkUDP4, NetworkUDP6:
		return true
	default:
		return false
	}
}

type DialTargets []AddressPort

func (t DialTargets) sameFamily(address Address) DialTargets {
	result := make(DialTargets, 0, len(t))
	for _, target := range t {
		if target.Addr().Is4() == address.Is4() {
			result = append(result, target)
		}
	}
	return result
}

func (t DialTargets) dualStack() bool {
	var (
		ipv4 bool
		ipv6 bool
	)
	for _, target := range t {
		if target.Addr().Is4() {
			ipv4 = true
		} else {
			ipv6 = true
		}
	}
	return ipv4 && ipv6
}

func (t DialTargets) partition() (primary, fallback DialTargets) {
	primaryIPv4 := t[0].Addr().Is4()
	for _, target := range t {
		if target.Addr().Is4() == primaryIPv4 {
			primary = append(primary, target)
		} else {
			fallback = append(fallback, target)
		}
	}
	return primary, fallback
}

func NewDialTargets(network DialNetwork, addresses []Address, port uint16) (DialTargets, error) {
	result := make(DialTargets, 0, len(addresses))
	for _, address := range addresses {
		address = address.Unmap()
		if network.accepts(address) {
			result = append(result, AddressPortFrom(address, port))
		}
	}
	if len(result) == 0 {
		return nil, errors.Errorf("no addresses for network %q", network)
	}
	return result, nil
}

type Network struct {
	resolver      *Resolver
	dialTarget    func(context.Context, DialNetwork, Address, AddressPort) (Conn, error)
	config        NetworkConfig
	resolverTurn  atomic.Uint64
	fallbackDelay time.Duration
}

func (n *Network) LookupNetIP(ctx context.Context, host string) ([]Address, error) {
	address, err := ParseAddress(host)
	if err == nil {
		return []Address{address}, nil
	}
	return n.resolver.LookupNetIP(ctx, "ip", host)
}

func (n *Network) DialContext(ctx context.Context, network, address string) (Conn, error) {
	dialNet := DialNetwork(network)
	targets, err := n.resolveTargets(ctx, dialNet, address, n.LookupNetIP)
	if err != nil {
		return nil, err
	}
	return n.dial(ctx, dialNet, targets)
}

func (n *Network) ListenICMP(family IPFamily) (*icmp.PacketConn, bool, error) {
	// fixme: make constants for ip4:icmp like values?
	sockets := [][2]string{{NetworkUDP4.String(), "0.0.0.0"}, {"ip4:icmp", "0.0.0.0"}}
	if family == IPv6Family {
		sockets = [][2]string{{NetworkUDP6.String(), "::"}, {"ip6:ipv6-icmp", "::"}}
	}

	var err error
	for i, socket := range sockets {
		var conn *icmp.PacketConn
		err = n.inNamespace(func() error {
			var err error
			conn, err = icmp.ListenPacket(socket[0], socket[1])
			return err
		})
		if err == nil {
			return conn, i == 0, nil
		}
	}
	return nil, false, errors.Wrapf(err, "failed to open icmp socket for %s", family)
}

func (n *Network) inNamespace(fn func() error) error {
	if n.config.Namespace == "" {
		return fn()
	}
	err := WithNamedNs(n.config.Namespace, fn)
	if err != nil {
		return errors.Wrapf(err, "failed to run in ns %q", n.config.Namespace)
	}
	return nil
}

func (n *Network) localAddress() (Address, error) {
	if n.config.LocalAddress.IsValid() {
		return n.config.LocalAddress, nil
	}
	if n.config.Interface == "" {
		return Address{}, nil
	}

	var address Address
	err := n.inNamespace(func() error {
		var err error
		address, err = InterfaceAddress(n.config.Interface)
		return err
	})
	return address, err
}

func (n *Network) resolveTargets(
	ctx context.Context,
	network DialNetwork,
	address string,
	lookup func(context.Context, string) ([]Address, error),
) (DialTargets, error) {
	addrPort, err := ParseAddressPort(address)
	if err == nil {
		return NewDialTargets(network, []Address{addrPort.Addr()}, addrPort.Port())
	}

	host, rawPort, err := SplitHostPort(address)
	if err != nil {
		return nil, err
	}
	port, err := strconv.ParseUint(rawPort, 10, 16)
	if err != nil {
		return nil, errors.Wrapf(err, "invalid port %q", rawPort)
	}

	addresses, err := lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	return NewDialTargets(network, addresses, uint16(port))
}

// resolverDial carries the queries of n.resolver: it replaces the address read
// from resolv.conf with the next configured resolver and dials it inside the
// namespace. A configured resolver named by hostname goes through systemLookup,
// which never substitutes and so cannot recurse.
func (n *Network) resolverDial(ctx context.Context, network, address string) (Conn, error) {
	dialNet := DialNetwork(network)
	address = n.resolverAddress(address)
	targets, err := n.resolveTargets(ctx, dialNet, address, n.systemLookup)
	if err != nil {
		return nil, errors.Wrapf(err, "resolver address %q", address)
	}
	return n.dial(ctx, dialNet, targets)
}

func (n *Network) resolverAddress(fallback string) string {
	if len(n.config.Resolvers) == 0 {
		return fallback
	}
	turn := n.resolverTurn.Add(1) - 1
	return n.config.Resolvers[turn%uint64(len(n.config.Resolvers))]
}

func (n *Network) systemLookup(ctx context.Context, host string) ([]Address, error) {
	resolver := &Resolver{PreferGo: true, Dial: n.systemResolverDial}
	return resolver.LookupNetIP(ctx, "ip", host)
}

func (n *Network) systemResolverDial(ctx context.Context, network, address string) (Conn, error) {
	dialNet := DialNetwork(network)
	addrPort, err := ParseAddressPort(address)
	if err != nil {
		return nil, errors.Wrapf(err, "system resolver address %q is not a literal IP:PORT", address)
	}
	targets, err := NewDialTargets(dialNet, []Address{addrPort.Addr()}, addrPort.Port())
	if err != nil {
		return nil, err
	}
	return n.dial(ctx, dialNet, targets)
}

func (n *Network) dial(ctx context.Context, network DialNetwork, targets DialTargets) (Conn, error) {
	local, err := n.localAddress()
	if err != nil {
		return nil, err
	}
	if local.IsValid() {
		local = local.Unmap()
		targets = targets.sameFamily(local)
		if len(targets) == 0 {
			return nil, errors.Errorf("no addresses matching local address %q", local)
		}
	}

	if network != NetworkTCP || !targets.dualStack() {
		return n.dialSerial(ctx, network, local, targets)
	}

	primary, fallback := targets.partition()
	return n.dialParallel(ctx, network, local, primary, fallback)
}

func (n *Network) dialParallel(
	ctx context.Context,
	network DialNetwork,
	local Address,
	primary DialTargets,
	fallback DialTargets,
) (Conn, error) {
	type dialResult struct {
		conn    Conn
		err     error
		primary bool
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	results := make(chan dialResult)
	returned := make(chan void)
	defer close(returned)

	start := func(targets DialTargets, primary bool) {
		conn, err := n.dialSerial(ctx, network, local, targets)
		select {
		case results <- dialResult{conn: conn, err: err, primary: primary}:
		case <-returned:
			if conn != nil {
				_ = conn.Close()
			}
		}
	}

	go start(primary, true)
	timer := time.NewTimer(n.fallbackDelay)
	defer timer.Stop()

	var (
		primaryErr   error
		fallbackErr  error
		primaryDone  bool
		fallbackDone bool
		fallbackRun  bool
	)
	for {
		select {
		case <-timer.C:
			fallbackRun = true
			go start(fallback, false)
		case result := <-results:
			if result.err == nil {
				return result.conn, nil
			}
			if result.primary {
				primaryErr = result.err
				primaryDone = true
				if !fallbackRun && timer.Stop() {
					fallbackRun = true
					go start(fallback, false)
				}
			} else {
				fallbackErr = result.err
				fallbackDone = true
			}
			if primaryDone && fallbackDone {
				if primaryErr != nil {
					return nil, primaryErr
				}
				return nil, fallbackErr
			}
		}
	}
}

func (n *Network) dialSerial(
	ctx context.Context,
	network DialNetwork,
	local Address,
	targets DialTargets,
) (Conn, error) {
	var firstErr error
	for i, target := range targets {
		dialCtx, cancel, err := n.dialContext(ctx, len(targets)-i)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			break
		}
		conn, err := n.dialTarget(dialCtx, network, local, target)
		cancel()
		if err == nil {
			return conn, nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	if firstErr == nil {
		firstErr = errors.New("no addresses to dial")
	}
	return nil, firstErr
}

func (n *Network) openTarget(
	ctx context.Context,
	network DialNetwork,
	local Address,
	target AddressPort,
) (Conn, error) {
	network = network.forAddress(target.Addr())
	dialer := n.dialer(network, local)
	var conn Conn
	err := n.inNamespace(func() error {
		var err error
		conn, err = dialer.DialContext(ctx, network.String(), target.String())
		return err
	})
	return conn, err
}

func (n *Network) dialer(network DialNetwork, local Address) *Dialer {
	dialer := &Dialer{}
	if !local.IsValid() {
		return dialer
	}

	ip := IP(local.AsSlice())
	if network.udp() {
		dialer.LocalAddr = &UDPAddr{IP: ip}
	} else {
		dialer.LocalAddr = &TCPAddr{IP: ip}
	}
	return dialer
}

func (n *Network) dialContext(ctx context.Context, remaining int) (context.Context, context.CancelFunc, error) {
	deadline, ok := ctx.Deadline()
	if !ok || remaining <= 1 {
		return ctx, func() {}, nil
	}

	dialDeadline, err := n.dialDeadline(time.Now(), deadline, remaining)
	if err != nil {
		return nil, nil, context.DeadlineExceeded
	}
	dialCtx, cancel := context.WithDeadline(ctx, dialDeadline)
	return dialCtx, cancel, nil
}

func (n *Network) dialDeadline(now, deadline time.Time, remaining int) (time.Time, error) {
	duration := deadline.Sub(now)
	if duration <= 0 {
		return time.Time{}, context.DeadlineExceeded
	}
	timeout := duration / time.Duration(remaining)
	if timeout < networkMinimumDialDuration {
		timeout = min(duration, networkMinimumDialDuration)
	}
	return now.Add(timeout), nil
}

func NewNetwork(config NetworkConfig) *Network {
	network := &Network{config: config, fallbackDelay: networkFallbackDelay}
	network.dialTarget = network.openTarget
	network.resolver = &Resolver{PreferGo: true, Dial: network.resolverDial}
	return network
}
