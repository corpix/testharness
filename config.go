package testharness

import (
	"reflect"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext/grpc"
	"git.tatikoma.dev/corpix/testharness/ext/ns"
	"github.com/creasty/defaults"
)

// Config contains the standard distribution's settings. Custom distributions
// embed it with yaml:",inline" alongside their own typed sections.
type Config struct {
	NS   ns.Config   `yaml:"ns"`
	GRPC grpc.Config `yaml:"grpc"`
}

// Validate checks the standard configuration sections.
func (c Config) Validate() error {
	if err := c.NS.Validate(); err != nil {
		return err
	}
	return c.GRPC.Validate()
}

// Distribution is the constraint a composed configuration satisfies by
// embedding the standard Config: the CLI requires it to reach the standard
// settings whatever sections the distribution adds.
type Distribution interface {
	StandardConfig() Config
}

// StandardConfig reports the standard settings a composed configuration
// carries: the constraint the CLI requires of a distribution's type.
func (c Config) StandardConfig() Config { return c }

// Defaults allocates a fresh configuration and applies its default tags.
// Callers can override it before passing it to New.
func Defaults[C any]() (C, error) {
	var cfg C
	if reflect.ValueOf(&cfg).Elem().Kind() != reflect.Struct {
		return cfg, errors.New("configuration must be a struct")
	}
	err := defaults.Set(&cfg)
	return cfg, err
}
