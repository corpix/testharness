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
	"golang.org/x/tools/txtar"
)

// An Archive is a script archive: its comment is the program and its files are
// fixtures extracted into the working directory. Plain script files parse as
// archives with no files.
type Archive = txtar.Archive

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

	// Log receives the execution transcript. Nil means the application's
	// stdout. Verbosity is engine configuration, see Engine.Quiet.
	Log io.Writer
}

// RunScript executes one script against the application's engine and tears the
// execution down. It creates the state, extracts the archive's files into the
// working directory, runs the program, and closes the state: background
// operations are canceled and joined and root cleanups run on every path,
// panics included. A failing script returns its classified error; a panicking
// command returns an error carrying the panic value and stack.
//
// The script runs on a goroutine of its own: a script that could not restore
// its namespace leaves that goroutine's thread locked inside the foreign
// namespace, and when the run ends the goroutine exits and the runtime
// retires the thread, so nothing continues contaminated.
func (a *App) RunScript(ctx context.Context, run *Run) error {
	if run == nil {
		return errors.New("RunScript: nil run")
	}
	name := run.Name
	if name == "" {
		name = "script"
	}
	if run.Script == nil {
		return errors.Errorf("%s: no script", name)
	}
	if run.Workdir == "" {
		return errors.Errorf("%s: no working directory", name)
	}
	workdir, err := filepath.Abs(run.Workdir)
	if err != nil {
		return errors.Errorf("%s: %w", name, err)
	}
	info, err := os.Stat(workdir)
	if err != nil {
		return errors.Errorf("%s: %w", name, err)
	}
	if !info.IsDir() {
		return errors.Errorf("%s: %s is not a directory", name, workdir)
	}

	state, err := testscript.NewState(ctx, workdir, run.Environ)
	if err != nil {
		return errors.Errorf("%s: %w", name, err)
	}

	log := run.Log
	if log == nil {
		log = a.Stdout
	}

	// The state is handed over to the script goroutine before it starts and
	// taken back after the run finished, so it stays single-goroutine. The
	// worker reports even when a handler leaves through runtime.Goexit.
	execErr := make(chan error, 1)
	go func() {
		err := errors.Errorf("%s: the script goroutine exited without returning", name)
		defer func() { execErr <- err }()
		err = a.runState(state, name, run.Script, log)
	}()
	err = <-execErr

	// Teardown runs on its own goroutine as well: no cleanup executes on the
	// script goroutine, whatever its thread ended up in. The state is idle
	// once Execute returned, so tearing it down from another goroutine is
	// safe. Like the script goroutine, it reports even when a cleanup leaves
	// through runtime.Goexit.
	teardown := make(chan error, 1)
	go func() {
		err := errors.Errorf("%s: the teardown goroutine exited without returning", name)
		defer func() { teardown <- err }()
		defer func() {
			if r := recover(); r != nil {
				err = errors.Errorf("%s: teardown panic: %v\n%s", name, r, debug.Stack())
			}
		}()
		err = state.CloseAndWait(log)
	}()
	if closeErr := <-teardown; closeErr != nil {
		err = stderrors.Join(err, closeErr)
	}
	return err
}

// runState extracts the archive's files and runs the program, converting a
// handler panic into an error: a panic is a programming defect, and the
// transcript and teardown still have to happen.
func (a *App) runState(state *State, name string, script *Archive, log io.Writer) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.Errorf("%s: panic: %v\n%s", name, r, debug.Stack())
		}
	}()
	if err := state.Setenv("WORK", state.Getwd()); err != nil {
		return errors.Errorf("%s: %w", name, err)
	}
	if err := state.ExtractFiles(script); err != nil {
		return errors.Errorf("%s: %w", name, err)
	}
	return a.engine.Execute(state, name, bufio.NewReader(bytes.NewReader(script.Comment)), log)
}
