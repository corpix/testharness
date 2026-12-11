// Package testharness hosts the testscript engine and the standard toolbox:
// a configured application with the standard extensions, the script
// execution a CLI or an embedding caller drives, and the typed configuration
// both share. The process-facing surface — command dispatch, configuration
// files, and presentation — is the cli package built on top of it.
//
// A distribution composes the two: it embeds Config, registers its script
// commands and CLI subcommands, and hands the process to cli.New. Embedded
// callers without a command line use New and RunScript directly.
package testharness

import (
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
