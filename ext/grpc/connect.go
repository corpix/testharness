package grpc

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	stderrors "errors"
	"os"
	"slices"
	"sync"
	"time"

	native "google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/internal/config"
	"git.tatikoma.dev/corpix/testharness/internal/ptr"
	"git.tatikoma.dev/corpix/testscript"
)

type connection struct {
	client      *native.ClientConn
	options     settings
	callOptions []native.CallOption
	local       *descriptors
	lifetime    context.Context
	cancel      context.CancelFunc
	network     *namespaceNetwork
	closeOnce   sync.Once
	closeErr    error
}

func (e *Extension) connect(inv *testscript.Invocation) (testscript.Task, error) {
	if len(inv.Args) == 0 || !config.IsNonEmptyASCII(inv.Args[0]) {
		return nil, testscript.ErrUsage
	}
	if inv.Background && inv.OperationName == "" {
		return nil, testscript.Usage(errors.New("connection requires a named operation"))
	}
	var options settings
	if err := options.apply(e.config.Defaults, e.dir); err != nil {
		return nil, err
	}
	target := inv.Args[0]
	if endpoint, ok := e.config.Endpoints[target]; ok {
		ptr.Assign(&target, endpoint.Target)
		if err := options.apply(endpoint.Options, e.dir); err != nil {
			return nil, err
		}
	}
	flags, err := parseFlags(inv.Args[1:], connectFlags)
	if err != nil {
		return nil, err
	}
	if flags.clearHeaders {
		options.headers = nil
	}
	if err := options.apply(flags.Options, inv.State.Getwd()); err != nil {
		return nil, testscript.Usage(err)
	}
	if err := options.validate(); err != nil {
		return nil, testscript.Usage(err)
	}
	if e.transport != nil && (options.plaintext || options.insecure || options.cacert != "" || options.cert != "") {
		return nil, testscript.Usage(errors.New("transport flags conflict with programmatic transport credentials"))
	}
	ctx := inv.Context()
	conn, err := e.openConnection(ctx, target, options)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, testscript.OperationFailed(err)
	}
	if err := own(inv, conn.close); err != nil {
		return nil, stderrors.Join(err, conn.close(context.Background()))
	}
	if err := publish(inv, conn); err != nil {
		return nil, err
	}
	if !inv.Background {
		return nil, e.connectionCommands(conn).bind(inv.Scope())
	}
	return func(ctx context.Context) (string, string, error) {
		<-ctx.Done()
		return "", "", nil
	}, nil
}

func (e *Extension) openConnection(ctx context.Context, target string, options settings) (*connection, error) {
	creds, err := e.credentials(options)
	if err != nil {
		return nil, err
	}
	local, err := loadDescriptors(ctx, options)
	if err != nil {
		return nil, errors.Wrap(err, "load descriptors")
	}
	network, err := captureNetwork()
	if err != nil {
		return nil, errors.Wrap(err, "capture network namespace")
	}
	if err := network.validateTarget(target, e.resolvers); err != nil {
		return nil, stderrors.Join(err, network.close())
	}
	// grpc-go selects the first channel-local builder for a scheme.
	dials := []native.DialOption{native.WithResolvers(network.builders(e.resolvers)...)}
	dials = append(dials, e.dialOptions...)
	dials = append(dials, native.WithTransportCredentials(creds), native.WithStatsHandler(trailerObserver{}))
	if e.perRPC != nil {
		dials = append(dials, native.WithPerRPCCredentials(e.perRPC))
	}
	if options.authority != "" {
		dials = append(dials, native.WithAuthority(options.authority))
	}
	dials = network.socketDialer(dials)
	client, err := native.NewClient(target, dials...)
	if err != nil {
		return nil, stderrors.Join(errors.Wrap(err, "construct channel"), network.close())
	}
	if err := network.validateTarget(client.CanonicalTarget(), e.resolvers); err != nil {
		return nil, stderrors.Join(err, client.Close(), network.close())
	}
	lifetime, cancel := context.WithCancel(context.Background())
	conn := &connection{
		client:      client,
		options:     options,
		callOptions: e.callOptions,
		local:       local,
		lifetime:    lifetime,
		cancel:      cancel,
		network:     network,
	}
	if options.connectTimeout > 0 {
		if err := e.connectionReady(ctx, client, options.connectTimeout); err != nil {
			return nil, stderrors.Join(err, conn.close(context.Background()))
		}
	}
	return conn, nil
}

func (e *Extension) connectionReady(parent context.Context, client *native.ClientConn, timeout time.Duration) error {
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	for {
		state := client.GetState()
		switch state {
		case connectivity.Ready:
			return nil
		case connectivity.Shutdown:
			return errors.New("channel shut down before becoming ready")
		case connectivity.Idle:
			client.Connect()
		}
		if !client.WaitForStateChange(ctx, state) {
			if parent.Err() != nil {
				return parent.Err()
			}
			return errors.New("channel did not become ready before connect-timeout")
		}
	}
}

func (e *Extension) credentials(options settings) (credentials.TransportCredentials, error) {
	if e.transport != nil {
		return e.transport.Clone(), nil
	}
	if options.plaintext {
		return insecure.NewCredentials(), nil
	}
	conf := &tls.Config{InsecureSkipVerify: options.insecure}
	if options.cacert != "" {
		data, err := os.ReadFile(options.cacert)
		if err != nil {
			return nil, errors.Wrap(err, "read cacert")
		}
		conf.RootCAs = x509.NewCertPool()
		if !conf.RootCAs.AppendCertsFromPEM(data) {
			return nil, errors.New("cacert contains no usable PEM certificates")
		}
	}
	if options.cert != "" {
		cert, err := tls.LoadX509KeyPair(options.cert, options.key)
		if err != nil {
			return nil, errors.Wrap(err, "load client certificate and key")
		}
		conf.Certificates = []tls.Certificate{cert}
	}
	return credentials.NewTLS(conf), nil
}

func (c *connection) close(context.Context) error {
	c.closeOnce.Do(func() {
		c.cancel()
		c.network.stop()
		c.closeErr = stderrors.Join(c.client.Close(), c.network.close())
	})
	return c.closeErr
}

func (c *connection) rpcSettings(f flags) (settings, error) {
	options := c.options
	if f.clearHeaders {
		options.headers = nil
	}
	err := options.applyRPC(f.Options)
	return options, err
}

func (c *connection) rpcContext(parent context.Context, options settings) (context.Context, func()) {
	ctx := metadata.NewOutgoingContext(parent, options.headers)
	var cancel context.CancelFunc
	if options.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, options.timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	stop := context.AfterFunc(c.lifetime, cancel)
	if c.lifetime.Err() != nil {
		cancel()
	}
	return ctx, func() {
		stop()
		cancel()
	}
}

func (c *connection) optionsFor(options settings) []native.CallOption {
	calls := slices.Clone(c.callOptions)
	if options.waitForReady != nil {
		calls = append(calls, native.WaitForReady(*options.waitForReady))
	}
	return calls
}
