package testharness_test

import (
	"bytes"
	"context"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"golang.org/x/tools/txtar"

	"git.tatikoma.dev/corpix/testscript"
)

func TestRunScriptReportsGoexitDuringExecutionAndTeardown(t *testing.T) {
	app := newApp(t)
	command := testscript.Command(
		testharness.CmdUsage{},
		testscript.Handlers{Foreground: func(inv *testharness.Invocation) (testharness.Task, error) {
			return nil, inv.InScope(func(scope *testharness.Scope) error {
				return scope.OnCleanup(func(context.Context) error {
					runtime.Goexit()
					return nil
				})
			})
		}},
	)
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Register("exit_thread", command); err != nil {
		t.Fatal(err)
	}
	_, err = app.RunScript(t.Context(), &testharness.Run{
		Script:  &testharness.Archive{Comment: []byte("exit_thread\n")},
		Workdir: t.TempDir(),
	})
	if err == nil || !strings.Contains(err.Error(), "execution goroutine exited") ||
		!strings.Contains(err.Error(), "teardown goroutine exited") {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRunScriptCanShareInitializedApp(t *testing.T) {
	app := newApp(t)
	for _, failuresOnly := range []bool{false, true} {
		t.Run(map[bool]string{false: "full", true: "failures-only"}[failuresOnly], func(t *testing.T) {
			t.Parallel()
			var log bytes.Buffer
			_, err := app.RunScript(t.Context(), &testharness.Run{
				Script:  &testharness.Archive{Comment: []byte("echo shared\n")},
				Workdir: t.TempDir(), Log: &log, FailuresOnly: failuresOnly,
			})
			if err != nil || (log.Len() == 0) != failuresOnly {
				t.Errorf("log=%q, error=%v", &log, err)
			}
		})
	}
}

// hang is the engine tests' stand-in for a long-running command: its task
// signals readiness on started, blocks until the context is canceled, and
// signals completion on done.
func hang(started, done chan struct{}) testharness.Cmd {
	return testscript.Command(
		testscript.CmdUsage{
			Summary: "block until canceled",
		},
		testscript.Both(func(inv *testscript.Invocation) (testscript.Task, error) {
			return func(ctx context.Context) (string, string, error) {
				started <- struct{}{}
				<-ctx.Done()
				done <- struct{}{}
				return "", "", ctx.Err()
			}, nil
		}),
	)
}

func TestRunScriptPassAndFail(t *testing.T) {
	app := newApp(t)
	stdout := &bytes.Buffer{}

	if _, err := app.RunScript(context.Background(), &testharness.Run{
		Name:    "pass.txtar",
		Script:  &testharness.Archive{Comment: []byte("# pass\n\necho one\nstdout '^one$'\n")},
		Workdir: t.TempDir(),
		Log:     stdout,
	}); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(stdout.String(), "> echo one") {
		t.Errorf("transcript = %q; want the echoed command", stdout.String())
	}

	_, err := app.RunScript(context.Background(), &testharness.Run{
		Name:    "fail.txtar",
		Script:  &testharness.Archive{Comment: []byte("exec false\n")},
		Workdir: t.TempDir(),
		Log:     stdout,
	})
	if err == nil {
		t.Fatal("failing script passed")
	}
	// The classification survives the harness boundary: a negated script could
	// have expected this failure.
	if !errors.Is(err, testscript.ErrOperation) {
		t.Errorf("error = %v; want an operation failure", err)
	}
	if !strings.Contains(err.Error(), "fail.txtar:1") {
		t.Errorf("error = %v; want the script location", err)
	}
}

func TestRunScriptTeardownJoinsOperations(t *testing.T) {
	app := newApp(t)
	started, done := make(chan struct{}, 1), make(chan struct{}, 1)
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Register("hang", hang(started, done)); err != nil {
		t.Fatal(err)
	}

	// The script cancels the operation but does not wait for it: teardown
	// joins what the script left behind, and the script still passes.
	_, err = app.RunScript(context.Background(), &testharness.Run{
		Script:  &testharness.Archive{Comment: []byte("hang &worker\ncancel *worker\n")},
		Workdir: t.TempDir(),
		Log:     io.Discard,
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	select {
	case <-started:
	default:
		t.Fatal("the operation never started")
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("background operation was not joined by teardown")
	}
}

func TestRunScriptCancellation(t *testing.T) {
	app := newApp(t)
	started, done := make(chan struct{}, 2), make(chan struct{}, 2)
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Register("hang", hang(started, done)); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	errs := make(chan error, 1)
	go func() {
		_, err := app.RunScript(ctx, &testharness.Run{
			Script:  &testharness.Archive{Comment: []byte("hang &worker\nhang &other\n")},
			Workdir: t.TempDir(),
			Log:     io.Discard,
		})
		errs <- err
	}()
	for i := 0; i < 2; i++ {
		<-started
	}
	cancel()

	select {
	case err := <-errs:
		if err == nil {
			t.Fatal("canceled run passed")
		}
		if !errors.Is(err, context.Canceled) {
			t.Errorf("error = %v; want context cancellation", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("RunScript did not return after cancellation")
	}
	for i := 0; i < 2; i++ {
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("canceled run did not join its operations")
		}
	}
}

func TestRunScriptPanicIsAnError(t *testing.T) {
	app := newApp(t)
	boom := testscript.Command(
		testscript.CmdUsage{
			Summary: "panic in the foreground",
		},
		testscript.Handlers{Foreground: func(*testscript.Invocation) (testscript.Task, error) {
			panic("body explosion")
		}},
	)
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Register("boom", boom); err != nil {
		t.Fatal(err)
	}

	stdout := &bytes.Buffer{}
	_, err = app.RunScript(context.Background(), &testharness.Run{
		Script:  &testharness.Archive{Comment: []byte("boom\n")},
		Workdir: t.TempDir(),
		Log:     stdout,
	})
	if err == nil {
		t.Fatal("panicking script passed")
	}
	if !strings.Contains(err.Error(), "body explosion") {
		t.Errorf("error = %v; want the panic value", err)
	}
	if !strings.Contains(stdout.String(), "> boom") {
		t.Errorf("transcript = %q; want the transcript up to the panic", stdout.String())
	}
}

func TestRunScriptEnvironment(t *testing.T) {
	app := newApp(t)
	log := &strings.Builder{}
	_, err := app.RunScript(context.Background(), &testharness.Run{
		Script: &testharness.Archive{Comment: []byte(
			"echo $WORK $GREETING\nstdout '^/.+ hi$'\n",
		)},
		Workdir: t.TempDir(),
		Environ: []string{"GREETING=hi"},
		Log:     log,
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	// The transcript shows the expanded line: WORK was set to the workdir and
	// GREETING came from the environment.
	if !strings.Contains(log.String(), "> echo") {
		t.Errorf("transcript = %q; want the expanded command", log.String())
	}
}

func TestRunScriptValidation(t *testing.T) {
	app := newApp(t)
	if _, err := app.RunScript(context.Background(), nil); err == nil {
		t.Error("nil run accepted")
	}
	if _, err := app.RunScript(context.Background(), &testharness.Run{Workdir: t.TempDir()}); err == nil {
		t.Error("nil script accepted")
	}
	if _, err := app.RunScript(context.Background(), &testharness.Run{Script: &testharness.Archive{}}); err == nil {
		t.Error("missing workdir accepted")
	}
	_, err := app.RunScript(context.Background(), &testharness.Run{
		Script:  &testharness.Archive{Comment: []byte("echo hi\n")},
		Workdir: filepath.Join(t.TempDir(), "missing"),
	})
	if err == nil {
		t.Error("missing workdir accepted")
	}
}

// TestRunScriptFixtures pins the archive contract: the archive's files are
// extracted into the working directory before execution.
func TestRunScriptFixtures(t *testing.T) {
	app := newApp(t)
	_, err := app.RunScript(context.Background(), &testharness.Run{
		Script: &testharness.Archive{
			Comment: []byte("cmp data expected\n"),
			Files: []txtar.File{
				{Name: "data", Data: []byte("payload\n")},
				{Name: "expected", Data: []byte("payload\n")},
			},
		},
		Workdir: t.TempDir(),
		Log:     io.Discard,
	})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
}
