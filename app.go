// Package testharness hosts the testscript engine and the standard toolbox:
// an application with the standard extensions, the script execution a CLI or
// an embedding caller drives, and the typed configuration both share. The
// process-facing surface — command dispatch, configuration files, and
// presentation — is the cli package built on top of it.
//
// A distribution composes the two: it embeds Config, registers its extensions
// through the application's registry, and hands the process to cli.New.
// Embedded callers without a command line use New and RunScript directly.
package testharness

import (
	"sync"

	"git.tatikoma.dev/corpix/testharness/ext"
	"git.tatikoma.dev/corpix/testscript"
)

// App owns an extension registry and, once materialized, the configured
// engine built from it. Registration happens through [App.Extensions] before
// the first engine materialization; after it, the registry is frozen and
// independent script runs share the engine. Callers must synchronize shared
// writers and other resources.
type App struct {
	mu       sync.Mutex
	exts     *Registry
	engine   *Engine
	buildErr error
}

// New installs the standard toolbox — ext.BuildRegistry builds the standard
// extensions from the effective configuration, using the builders their
// packages registered — and returns an application over the result. To start
// from the standard defaults, use Defaults[Config].
func New(cfg Config) (*App, error) {
	return NewWithOptions(cfg, AppOptions{})
}

// AppOptions supplies runtime settings for constructing an application.
type AppOptions struct {
	// ConfigDirectory is the base directory for relative paths in the
	// supplied configuration. The default is the process working directory.
	ConfigDirectory string
}

// NewWithOptions constructs an application using the supplied runtime settings.
func NewWithOptions(cfg Config, opts AppOptions) (*App, error) {
	exts, err := ext.BuildRegistry(ext.BuildOptions{ConfigDirectory: opts.ConfigDirectory}, cfg.NS, cfg.GRPC)
	if err != nil {
		return nil, err
	}
	return &App{exts: exts}, nil
}

// Extensions returns the application's extension registry. Register,
// unregister and override extensions before materializing the engine; the
// registry is frozen afterwards.
func (a *App) Extensions() *Registry { return a.exts }

// Engine materializes the underlying engine from the extension registry: the
// registry is frozen and every extension installs its commands and
// conditions, in sorted name order. Later calls return the same engine.
// Register commands and conditions directly on the returned engine before
// executing scripts.
func (a *App) Engine() (*Engine, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.engine != nil || a.buildErr != nil {
		return a.engine, a.buildErr
	}
	engine := testscript.NewEngine()
	a.exts.Freeze()
	if err := a.exts.Install(engine); err != nil {
		a.buildErr = err
		return nil, err
	}
	a.engine = engine
	return engine, nil
}
