package testharness

import (
	"reflect"

	"github.com/creasty/defaults"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext"
)

// Config is the standard distribution's extension configuration.
type Config = ext.Config

// Distribution is the constraint a composed configuration satisfies by
// embedding the standard Config: the CLI requires it to reach the standard
// settings whatever sections the distribution adds.
type Distribution interface {
	StandardConfig() Config
}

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
