// Package grpc installs a dynamic gRPC client in the testharness toolbox.
package grpc

import (
	"context"
	"path/filepath"
	"slices"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext"
	"git.tatikoma.dev/corpix/testscript"
	native "google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/resolver"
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

// Option can configure a new extension or override the registered builtin.
type Option func(*Extension) error

func (o Option) Apply(extension ext.Extension) error {
	e, ok := extension.(*Extension)
	if !ok {
		return errors.Wrapf(ext.ErrInvalidOption, "grpc option does not apply to %T", extension)
	}
	return o(e)
}

// WithConfigDirectory sets the base for paths originating in configuration.
func WithConfigDirectory(dir string) Option {
	return func(e *Extension) error {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		e.dir = abs
		return nil
	}
}

// WithDialOptions adds native channel options. Use the typed options below
// for credentials and resolvers. The isolated path controls socket creation.
func WithDialOptions(options ...native.DialOption) Option {
	options = slices.Clone(options)
	return func(e *Extension) error {
		e.dialOptions = append(slices.Clone(e.dialOptions), options...)
		return nil
	}
}

// WithCallOptions adds native options to application and reflection RPCs.
func WithCallOptions(options ...native.CallOption) Option {
	options = slices.Clone(options)
	return func(e *Extension) error {
		e.callOptions = append(slices.Clone(e.callOptions), options...)
		return nil
	}
}

// WithTransportCredentials selects credentials for connections using the
// default transport security settings.
func WithTransportCredentials(creds credentials.TransportCredentials) Option {
	return func(e *Extension) error {
		if creds == nil {
			return errors.New("grpc: nil transport credentials")
		}
		e.transport = creds.Clone()
		return nil
	}
}

// WithPerRPCCredentials supplies native credentials to every RPC.
func WithPerRPCCredentials(creds credentials.PerRPCCredentials) Option {
	return func(e *Extension) error {
		if creds == nil {
			return errors.New("grpc: nil per-RPC credentials")
		}
		e.perRPC = creds
		return nil
	}
}

// WithResolvers supplies channel-local builders. In an isolated namespace,
// additional schemes must resolve without opening sockets outside that namespace.
func WithResolvers(builders ...resolver.Builder) Option {
	builders = slices.Clone(builders)
	return func(e *Extension) error {
		for _, builder := range builders {
			if builder == nil || builder.Scheme() == "" {
				return errors.New("grpc: invalid resolver builder")
			}
		}
		e.resolvers = append(slices.Clone(e.resolvers), builders...)
		return nil
	}
}

func init() {
	ext.RegisterWithOptions(func(config Config, opts ext.BuildOptions) (ext.Extension, error) {
		if opts.ConfigDirectory == "" {
			return New(config)
		}
		return New(config, WithConfigDirectory(opts.ConfigDirectory))
	})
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
	cloned := Config{Defaults: copyOptions(config.Defaults), Endpoints: make(map[string]Endpoint, len(config.Endpoints))}
	for name, endpoint := range config.Endpoints {
		cloned.Endpoints[name] = Endpoint{Target: copyValue(endpoint.Target), Options: copyOptions(endpoint.Options)}
	}
	e := &Extension{config: cloned, dir: dir}
	for _, option := range options {
		if err := option(e); err != nil {
			return nil, err
		}
	}
	return e, nil
}

func copyValue[T any](src *T) *T {
	if src == nil {
		return nil
	}
	value := *src
	return &value
}

func copyOptions(o Options) Options {
	o.Timeout, o.ConnectTimeout = copyValue(o.Timeout), copyValue(o.ConnectTimeout)
	o.MaxRecv, o.MaxSend = copyValue(o.MaxRecv), copyValue(o.MaxSend)
	o.Plaintext, o.Insecure = copyValue(o.Plaintext), copyValue(o.Insecure)
	o.WaitForReady, o.Reflection = copyValue(o.WaitForReady), copyValue(o.Reflection)
	o.CAcert, o.Cert, o.Key = copyValue(o.CAcert), copyValue(o.Cert), copyValue(o.Key)
	o.Authority, o.Protoset = copyValue(o.Authority), copyValue(o.Protoset)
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

func (e *Extension) Name() string { return Name }

func (e *Extension) With(options ...ext.Option) (ext.Extension, error) {
	clone := *e
	for _, option := range options {
		if err := option.Apply(&clone); err != nil {
			return nil, err
		}
	}
	return &clone, nil
}

type commands map[string]testscript.Cmd

func (e *Extension) Install(engine *testscript.Engine) error {
	group := e.connectionCommands(nil)
	for key, cmd := range streamCommands(nil) {
		group[key] = cmd
	}
	group["connect"] = command("open a gRPC connection", "TARGET [OPTIONS]", testscript.Both(e.connect))
	return engine.Register(Name, command("invoke a native gRPC operation",
		"connect|call|stream|send|recv|close-send|finish|list|describe ...", testscript.Both(group.run)))
}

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

func command(summary, args string, handlers testscript.Handlers) testscript.Cmd {
	return testscript.Command(testscript.CmdUsage{Summary: summary, Args: args}, handlers)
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
