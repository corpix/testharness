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
	"bufio"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"
	"sync"

	"git.tatikoma.dev/corpix/atlas/errors"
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

// New constructs the application with the configured standard extensions.
// Use Defaults[Config] to start from the standard defaults.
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
	exts, err := cfg.BuildRegistry(ext.BuildOptions{ConfigDirectory: opts.ConfigDirectory})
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
// registry is frozen, the match command is assembled from the registry's
// matchers when any are registered, and every extension installs its
// commands and conditions, in sorted name order. Later calls return the
// same engine.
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

// RunScript executes one script against the application's engine and tears the
// execution down. It creates the state, extracts the archive's files into the
// working directory, runs the program, and closes the state: background
// operations are canceled and joined before root cleanups, panics included.
// An error matching [testscript.ErrShutdownIncomplete] means operations
// outlived the shutdown bound and cleanup is pending. RunScript does not
// expose its state for retry. The caller must retain resources those
// operations may still use, including Workdir.
// It returns the execution summary — a skipped script, a
// clean stop and its reason — alongside the classified error; a panicking
// command returns an error carrying the panic value and stack.
//
// The script runs on one worker goroutine: a handler or cleanup that leaves
// through runtime.Goexit does not terminate the caller, and the worker reports
// both phases' outcomes. The worker owns the state from creation through
// teardown, so callers must not touch it.
func (a *App) RunScript(ctx context.Context, run *Run) (Execution, error) {
	var execution testscript.Execution
	if run == nil {
		return execution, errors.New("RunScript: nil run")
	}
	name := run.Name
	if name == "" {
		name = "script"
	}
	if run.Script == nil {
		return execution, errors.Errorf("%s: no script", name)
	}
	if run.Workdir == "" {
		return execution, errors.Errorf("%s: no working directory", name)
	}
	engine, err := a.Engine()
	if err != nil {
		return execution, errors.Errorf("%s: %w", name, err)
	}
	workdir, err := filepath.Abs(run.Workdir)
	if err != nil {
		return execution, errors.Errorf("%s: %w", name, err)
	}
	info, err := os.Stat(workdir)
	if err != nil {
		return execution, errors.Errorf("%s: %w", name, err)
	}
	if !info.IsDir() {
		return execution, errors.Errorf("%s: %s is not a directory", name, workdir)
	}

	state, err := testscript.NewState(ctx, workdir, run.Environ)
	if err != nil {
		return execution, errors.Errorf("%s: %w", name, err)
	}

	log := run.Log
	if log == nil {
		log = io.Discard
	}

	// One worker owns the state through teardown and protects the caller
	// against runtime.Goexit in an extension.
	done := make(chan error, 1)
	go func() {
		var scriptErr, closeErr error
		var closeLog bytes.Buffer
		defer func() {
			done <- errors.Join(scriptErr, closeErr)
		}()
		defer func() {
			if run.FailuresOnly && closeErr != nil {
				var logErr error
				defer func() { closeErr = errors.Join(closeErr, logErr) }()
				a.runPhase(&logErr, name, "teardown transcript", func() error {
					_, err := closeLog.WriteTo(log)
					return err
				})
			}
		}()
		defer func() {
			writer := log
			if run.FailuresOnly {
				writer = &closeLog
			}
			a.runPhase(&closeErr, name, "teardown", func() error { return state.CloseAndWait(writer) })
		}()
		a.runPhase(&scriptErr, name, "execution", func() (err error) {
			if err := state.Setenv("WORK", workdir); err != nil {
				return errors.Errorf("%s: %w", name, err)
			}
			if err := state.ExtractFiles(run.Script); err != nil {
				return errors.Errorf("%s: %w", name, err)
			}
			execution, err = engine.ExecuteWith(state, name, bufio.NewReader(bytes.NewReader(run.Script.Comment)),
				testscript.ExecuteOptions{Log: log, FailuresOnly: run.FailuresOnly})
			return err
		})
	}()
	err = <-done
	return execution, err
}

func (a *App) runPhase(result *error, name, phase string, fn func() error) {
	*result = errors.Errorf("%s: %s goroutine exited without returning", name, phase)
	defer func() {
		if r := recover(); r != nil {
			*result = errors.Errorf("%s: %s panic: %v\n%s", name, phase, r, debug.Stack())
		}
	}()
	*result = fn()
}
