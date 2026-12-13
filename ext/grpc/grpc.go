// Package grpc installs a dynamic gRPC client in the testharness toolbox.
package grpc

import (
	"context"
	"path/filepath"
	"slices"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/resolver"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/internal/ptr"
	"git.tatikoma.dev/corpix/testscript"
)

const Name = "grpc"

// Extension is the configured gRPC command group.
type Extension struct {
	config      Config
	dir         string
	dialOptions []grpc.DialOption
	callOptions []grpc.CallOption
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

type commands map[string]testscript.Cmd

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
