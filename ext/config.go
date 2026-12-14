package ext

import (
	"slices"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext/grpc"
	"git.tatikoma.dev/corpix/testharness/ext/jq"
	"git.tatikoma.dev/corpix/testharness/ext/ns"

	"git.tatikoma.dev/corpix/testscript"
)

// Config contains the standard extensions' settings. Embed it with
// yaml:",inline" to add distribution-specific settings.
type Config struct {
	NS   ns.Config   `yaml:"ns"`
	GRPC grpc.Config `yaml:"grpc"`
}

// StandardConfig returns the standard part of a distribution's configuration.
func (c Config) StandardConfig() Config { return c }

// Validate checks the standard extension sections.
func (c Config) Validate() error {
	if err := c.NS.Validate(); err != nil {
		return err
	}
	return c.GRPC.Validate()
}

// BuildRegistry builds the configured standard extensions, registers the
// configuration-free jq command, and teaches the toolbox's match command
// the jq matching mode.
func (c Config) BuildRegistry(opts BuildOptions) (*Registry, error) {
	reg, err := BuildRegistry(opts, c.NS, c.GRPC)
	if err != nil {
		return nil, err
	}
	reg.MustRegister(jq.New())
	reg.MustRegisterMatcher(jq.Name, jq.Matcher)
	return reg, nil
}

func buildNS(cfg ns.Config, _ BuildOptions) (Extension, error) {
	e, err := ns.New(cfg)
	if err != nil {
		return nil, err
	}
	return &configurableExtension[*ns.Extension, ns.Option]{extension: e}, nil
}

func buildGRPC(cfg grpc.Config, opts BuildOptions) (Extension, error) {
	var options []grpc.Option
	if opts.ConfigDirectory != "" {
		options = append(options, grpc.WithConfigDirectory(opts.ConfigDirectory))
	}
	e, err := grpc.New(cfg, options...)
	if err != nil {
		return nil, err
	}
	return &configurableExtension[*grpc.Extension, grpc.Option]{extension: e}, nil
}

// NSOptions adapts namespace options for a registry override.
func NSOptions(opts ...ns.Option) Option {
	return extensionOptions[ns.Option](slices.Clone(opts))
}

// GRPCOptions adapts gRPC options for a registry override.
func GRPCOptions(opts ...grpc.Option) Option {
	return extensionOptions[grpc.Option](slices.Clone(opts))
}

type configurableExtension[T interface {
	Extension
	With(...O) (T, error)
}, O any] struct {
	extension T
}

func (e *configurableExtension[T, O]) Name() string { return e.extension.Name() }

func (e *configurableExtension[T, O]) Install(engine *testscript.Engine) error {
	return e.extension.Install(engine)
}

func (e *configurableExtension[T, O]) With(opts ...Option) (Extension, error) {
	pending := &optionTarget[O]{Extension: e.extension}
	for _, opt := range opts {
		if err := opt.Apply(pending); err != nil {
			return nil, err
		}
	}
	updated, err := e.extension.With(pending.options...)
	if err != nil {
		return nil, err
	}
	return &configurableExtension[T, O]{extension: updated}, nil
}

// Collect the options on a temporary target, then let the implementation
// validate the full set in one call.
type optionTarget[O any] struct {
	Extension
	options []O
}

type extensionOptions[O any] []O

func (o extensionOptions[O]) Apply(e Extension) error {
	target, ok := e.(*optionTarget[O])
	if !ok {
		return errors.Wrapf(ErrInvalidOption, "option does not apply to %T", e)
	}
	target.options = append(target.options, o...)
	return nil
}
