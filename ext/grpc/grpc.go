// Package grpc installs a dynamic gRPC client in the testharness toolbox.
package grpc

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	stderrors "errors"
	"os"
	"path/filepath"
	"slices"
	"time"

	native "google.golang.org/grpc"
	"google.golang.org/grpc/connectivity"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/resolver"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/internal/config"
	"git.tatikoma.dev/corpix/testharness/internal/ptr"
	"git.tatikoma.dev/corpix/testscript"
)

const Name = "grpc"

// Extension is the configured gRPC command group.
type Extension struct {
	config      Config
	dir         string
	dialOptions []native.DialOption
	callOptions []native.CallOption
	transport   credentials.TransportCredentials
	perRPC      credentials.PerRPCCredentials
	resolvers   []resolver.Builder
}

func (e *Extension) Name() string { return Name }

// With returns a copy with the supplied options applied.
func (e *Extension) With(options ...Option) (*Extension, error) {
	clone := *e
	for _, option := range options {
		if err := option(&clone); err != nil {
			return nil, err
		}
	}
	return &clone, nil
}

// New validates configuration and constructs an extension.
func New(config Config, options ...Option) (*Extension, error) {
	if err := config.Validate(); err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(".")
	if err != nil {
		return nil, err
	}
	cloned := Config{
		Defaults:  copyOptions(config.Defaults),
		Endpoints: make(map[string]Endpoint, len(config.Endpoints)),
	}
	for name, endpoint := range config.Endpoints {
		cloned.Endpoints[name] = Endpoint{
			Target:  ptr.Clone(endpoint.Target),
			Options: copyOptions(endpoint.Options),
		}
	}
	e := &Extension{config: cloned, dir: dir}
	for _, option := range options {
		if err := option(e); err != nil {
			return nil, err
		}
	}
	return e, nil
}

func (e *Extension) Install(engine *testscript.Engine) error {
	group := e.connectionCommands(nil)
	for key, cmd := range streamCommands(nil) {
		group[key] = cmd
	}
	group["connect"] = command("open a gRPC connection", "TARGET [OPTIONS]", testscript.Both(e.connect))
	return engine.Register(
		Name,
		command(
			"invoke a gRPC operation",
			"connect|call|stream|send|recv|close-send|finish|list|describe ...",
			testscript.Both(group.run),
		),
	)
}

func (e *Extension) connectionCommands(bound *connection) commands {
	prefix := ""
	if bound == nil {
		prefix = "*CONN "
	}
	return commands{
		"call":     command("invoke a unary RPC", prefix+"METHOD [OPTIONS]", testscript.Both(call(bound))),
		"stream":   command("open a streaming RPC", prefix+"METHOD [OPTIONS]", testscript.Both(openStream(bound))),
		"list":     command("list services or methods", prefix+"[SERVICE]", testscript.Handlers{Foreground: introspect(bound, false)}),
		"describe": command("print a protobuf descriptor", prefix+"SYMBOL", testscript.Handlers{Foreground: introspect(bound, true)}),
	}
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

type commands map[string]testscript.Cmd

func (group commands) run(inv *testscript.Invocation) (testscript.Task, error) {
	if len(inv.Args) == 0 {
		return nil, testscript.ErrUsage
	}
	name := inv.Args[0]
	cmd := group[name]
	if cmd == nil {
		return nil, testscript.Usage(errors.Errorf("unknown grpc subcommand %q", name))
	}
	handlers := cmd.Handlers()
	run := handlers.Foreground
	if inv.Background {
		run = handlers.Background
	}
	if run == nil {
		return nil, testscript.Usage(errors.Errorf("invalid execution mode for grpc %s", name))
	}
	nested := *inv
	nested.Args, nested.Raw = inv.Args[1:], inv.Raw[1:]
	task, err := run(&nested)
	if err == testscript.ErrUsage {
		return nil, testscript.Usage(errors.Errorf("usage: grpc %s %s", name, cmd.Usage().Args))
	}
	return task, err
}

func (group commands) bind(scope *testscript.Scope) error {
	for name, cmd := range group {
		if err := scope.Bind(name, cmd); err != nil {
			return err
		}
	}
	return nil
}

func resource[T any](inv *testscript.Invocation, bound *T) (*T, []string, error) {
	if bound != nil {
		return bound, inv.Args, nil
	}
	if len(inv.Raw) == 0 {
		return nil, nil, testscript.ErrUsage
	}
	op, err := inv.ResolveRef(inv.Raw[0])
	if err != nil {
		return nil, nil, err
	}
	value, ok := op.Resource()
	if !ok {
		return nil, nil, testscript.OperationFailed(errors.New("operation has no available resource"))
	}
	result, ok := value.(*T)
	if !ok {
		return nil, nil, testscript.Usage(errors.New("operation publishes a different resource type"))
	}
	return result, inv.Args[1:], nil
}

func own(inv *testscript.Invocation, cleanup func(context.Context) error) error {
	if inv.Background {
		return inv.OnCleanup(cleanup)
	}
	return inv.Scope().OnCleanup(cleanup)
}

func publish(inv *testscript.Invocation, value any) error {
	if !inv.Background {
		return nil
	}
	if inv.OperationName == "" {
		return testscript.Usage(errors.New("resource requires a named background operation"))
	}
	return inv.Publish(value)
}

func command(summary, args string, handlers testscript.Handlers) testscript.Cmd {
	return testscript.Command(testscript.CmdUsage{Summary: summary, Args: args}, handlers)
}

func copyOptions(o Options) Options {
	o.Timeout, o.ConnectTimeout = ptr.Clone(o.Timeout), ptr.Clone(o.ConnectTimeout)
	o.MaxRecv, o.MaxSend = ptr.Clone(o.MaxRecv), ptr.Clone(o.MaxSend)
	o.Plaintext, o.Insecure = ptr.Clone(o.Plaintext), ptr.Clone(o.Insecure)
	o.WaitForReady, o.Reflection = ptr.Clone(o.WaitForReady), ptr.Clone(o.Reflection)
	o.CAcert, o.Cert, o.Key = ptr.Clone(o.CAcert), ptr.Clone(o.Cert), ptr.Clone(o.Key)
	o.Authority, o.Protoset = ptr.Clone(o.Authority), ptr.Clone(o.Protoset)
	if o.Proto != nil {
		paths := slices.Clone(*o.Proto)
		o.Proto = &paths
	}
	if o.ImportPath != nil {
		paths := slices.Clone(*o.ImportPath)
		o.ImportPath = &paths
	}
	if o.Headers != nil {
		headers := make(map[string][]string, len(*o.Headers))
		for key, values := range *o.Headers {
			headers[key] = slices.Clone(values)
		}
		o.Headers = &headers
	}
	return o
}
