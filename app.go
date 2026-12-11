// Package testharness hosts the testscript engine and the standard toolbox.
package testharness

import (
	"fmt"
	"path/filepath"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext/ns"
	"git.tatikoma.dev/corpix/testscript"
)

// App owns a configured engine. After registration, independent script runs
// can share it. Callers must synchronize shared writers and other resources.
type App struct {
	engine *Engine
}

// New validates an effective configuration and initializes the standard
// toolbox. To start from the standard defaults, use Defaults[Config].
func New(cfg Config) (*App, error) {
	if err := cfg.NS.Validate(); err != nil {
		return nil, err
	}
	dir, err := filepath.Abs(cfg.NS.Directory)
	if err != nil {
		return nil, errors.Errorf("ns.directory: %w", err)
	}
	engine := testscript.NewEngine()
	for name, cmd := range ns.Commands(dir) {
		if err := engine.Register(name, cmd); err != nil {
			return nil, errors.Errorf("register %s: %w", name, err)
		}
	}
	return &App{engine: engine}, nil
}

// Engine returns the underlying engine. Register commands and conditions
// before executing scripts.
func (a *App) Engine() *Engine { return a.engine }

// StatusError carries a process exit status for a CLI action.
type StatusError struct {
	Status int
	Err    error
}

func (e *StatusError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("exit status %d", e.Status)
	}
	return e.Err.Error()
}

func (e *StatusError) Unwrap() error { return e.Err }

// Exit wraps an error with the process status Main should use.
func Exit(err error, status int) error { return &StatusError{Status: status, Err: err} }
