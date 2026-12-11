package testharness

import (
	"bufio"
	"bytes"
	"context"
	stderrors "errors"
	"io"
	"os"
	"path/filepath"
	"runtime/debug"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testscript"
)

// A Run describes one script execution.
type Run struct {
	// Name labels the script in diagnostics and transcripts. It defaults to
	// "script".
	Name string

	// Script is the archive to execute.
	Script *Archive

	// Workdir is the directory the script starts in. It must exist; RunScript
	// neither creates nor removes it.
	Workdir string

	// Environ is the initial environment, in the form "key=value". Nil means
	// the process environment. WORK is set to Workdir.
	Environ []string

	// Log receives the script and teardown transcript. Nil discards it.
	Log io.Writer

	// FailuresOnly omits the transcript of successful sections and teardown.
	FailuresOnly bool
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
			done <- stderrors.Join(scriptErr, closeErr)
		}()
		defer func() {
			if run.FailuresOnly && closeErr != nil {
				var logErr error
				defer func() { closeErr = stderrors.Join(closeErr, logErr) }()
				runPhase(&logErr, name, "teardown transcript", func() error {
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
			runPhase(&closeErr, name, "teardown", func() error { return state.CloseAndWait(writer) })
		}()
		runPhase(&scriptErr, name, "execution", func() (err error) {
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

func runPhase(result *error, name, phase string, fn func() error) {
	*result = errors.Errorf("%s: %s goroutine exited without returning", name, phase)
	defer func() {
		if r := recover(); r != nil {
			*result = errors.Errorf("%s: %s panic: %v\n%s", name, phase, r, debug.Stack())
		}
	}()
	*result = fn()
}
