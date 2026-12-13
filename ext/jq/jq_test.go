package jq_test

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/tools/txtar"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/ext"
	client "git.tatikoma.dev/corpix/testharness/ext/grpc"
	"git.tatikoma.dev/corpix/testharness/ext/jq"
	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	jqdata "git.tatikoma.dev/corpix/testharness/test/data/jq"
	"git.tatikoma.dev/corpix/testscript"
)

func fixture(t *testing.T, fixtures fs.FS, name string) *txtar.Archive {
	t.Helper()
	data, err := fs.ReadFile(fixtures, name)
	if err != nil {
		t.Fatal(err)
	}
	return txtar.Parse(data)
}

func execute(t *testing.T, app *testharness.App, archive *txtar.Archive, env ...string) (string, error) {
	t.Helper()
	var log bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	_, err := app.RunScript(ctx, &testharness.Run{
		Script: archive, Workdir: t.TempDir(),
		Environ: append(os.Environ(), env...), Log: &log,
	})
	return log.String(), err
}

func appFor(t *testing.T) *testharness.App {
	t.Helper()
	cfg, err := testharness.Defaults[testharness.Config]()
	if err != nil {
		t.Fatal(err)
	}
	app, err := testharness.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

// TestJQFixtures runs the shared fixture scripts through the standard
// toolbox: the same archives the packaged CLI runs in the VM suite.
func TestJQFixtures(t *testing.T) {
	app := appFor(t)
	for _, name := range []string{"basic.txtar", "inputs.txtar", "vars.txtar", "errors.txtar", "background.txtar"} {
		t.Run(name, func(t *testing.T) {
			log, err := execute(t, app, fixture(t, jqdata.Files, name))
			if err != nil {
				t.Fatalf("%v\n%s", err, log)
			}
		})
	}
}

// TestJQGRPCFixture runs the gRPC composition fixture against the synthetic
// server, through the standard toolbox.
func TestJQGRPCFixture(t *testing.T) {
	serverCfg, dir, env := grpcserver.RPCFixtures(t)
	cfg, err := testharness.Defaults[testharness.Config]()
	if err != nil {
		t.Fatal(err)
	}
	cfg.GRPC = serverCfg
	app, err := testharness.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Extensions().Override(client.Name, ext.GRPCOptions(client.WithConfigDirectory(dir))); err != nil {
		t.Fatal(err)
	}
	log, err := execute(t, app, fixture(t, jqdata.Files, "grpc.txtar"), env...)
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
}

// TestJQUsageErrors pins the usage contract: every malformed invocation is a
// usage failure, and usage failures are terminal — no expectation absorbs
// them.
func TestJQUsageErrors(t *testing.T) {
	app := appFor(t)
	for _, tc := range []struct{ name, script string }{
		{"missing filter", "jq\n"},
		{"missing filter with flags", "jq -n\n"},
		{"unknown long option", "jq -n --bogus '.'\n"},
		{"unknown short option", "jq -nz '.'\n"},
		{"inline boolean value", "jq -n --exit-status=1 '.'\n"},
		{"inline binding value", "jq --arg=name=value '$name'\n"},
		{"trailing f without a value", "jq -nf\n"},
		{"empty filter file", "jq -n -f ''\n"},
		{"empty from-file value", "jq -n --from-file= ''\n"},
		{"arg without values", "jq -n --arg x\n"},
		{"one binding argument", "jq -n --arg x '.'\n"},
		{"invalid variable name", "jq -n --arg 1bad v '$x'\n"},
		{"dollar-prefixed variable name", "jq -n --arg $x v '$$x'\n"},
		{"duplicate binding", "jq -n --arg x a --arg x b '$x'\n"},
		{"duplicate across options", "jq -n --arg x a --argjson x 1 '$x'\n"},
		{"slurpfile without values", "jq -n --slurpfile x\n"},
		{"malformed argjson", "jq -n --argjson x '{bad' '$x'\n"},
		{"trailing argjson value", "jq -n --argjson x '1 2' '$x'\n"},
		{"empty argjson", "jq -n --argjson x '' '$x'\n"},
		{"two stdin selectors", "jq -c . - -\n"},
		{"stderr with files", "jq --stderr -c '.' f.json\n"},
		{"unbound variable", "jq -ne '$undefined'\n"},
		{"syntax error", "jq -n 'invalid syntax here'\n"},
		{"negated syntax error", "! jq -n 'invalid syntax here'\n"},
		{"undefined function", "jq -ne 'debug'\n"},
		{"module import", "jq -n 'import \"m\" as m; .'\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log, err := execute(t, app, &testharness.Archive{Comment: []byte(tc.script)})
			if err == nil || !errors.Is(err, testscript.ErrUsage) {
				t.Fatalf("error = %v; want a terminal usage failure\n%s", err, log)
			}
		})
	}
}

// TestJQNegationAcceptsAssertions pins that a negated assertion failure is
// tolerated while a negated usage error still fails the script.
func TestJQNegationAcceptsAssertions(t *testing.T) {
	app := appFor(t)
	if log, err := execute(t, app, &testharness.Archive{Comment: []byte("! jq -ne 'false'\n")}); err != nil {
		t.Fatalf("negated assertion: %v\n%s", err, log)
	}
	if log, err := execute(t, app, &testharness.Archive{Comment: []byte("? jq -n 'error(\"x\")'\n")}); err != nil {
		t.Fatalf("tolerated evaluation error: %v\n%s", err, log)
	}
}

// TestJQCancellation proves that cancellation reaches the evaluation itself:
// the filter never terminates naturally, so wait can only return once the
// gojq evaluation has observed its context.
func TestJQCancellation(t *testing.T) {
	app := appFor(t)
	for _, tc := range []struct{ name, filter string }{
		{"nonterminating filter", "def forever: forever; forever"},
		{"unbounded results", "repeat(1)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			script := "jq -n '" + tc.filter + "' &job\nsleep 200ms\ncancel *job\nwait *job\n"
			log, err := execute(t, app, &testharness.Archive{Comment: []byte(script)})
			if err != nil {
				t.Fatalf("%v\n%s", err, log)
			}
			// The cancellation request is not a failure: the wait reports the
			// operation as canceled, and jq emitted nothing.
			if !strings.Contains(log, "canceled") {
				t.Errorf("transcript does not report the cancellation:\n%s", log)
			}
		})
	}
}

// TestJQDeadlineCancellation proves that a deadline interrupts both the wait
// and the evaluation, and that teardown joins the canceled operation.
func TestJQDeadlineCancellation(t *testing.T) {
	app := appFor(t)
	script := "jq -n 'def forever: forever; forever' &job\nwait *job\n"
	var log bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	_, err := app.RunScript(ctx, &testharness.Run{
		Script: &testharness.Archive{Comment: []byte(script)}, Workdir: t.TempDir(), Log: &log,
	})
	if err == nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v; want the run deadline\n%s", err, &log)
	}
}

// TestJQLongRawLine proves raw input has no line-length limit.
func TestJQLongRawLine(t *testing.T) {
	app := appFor(t)
	line := strings.Repeat("x", 200_000)
	archive := &testharness.Archive{
		Comment: []byte("jq -Rc 'length' long.txt\nstdout '^200000$'\n"),
		Files:   []txtar.File{{Name: "long.txt", Data: []byte(line + "\n")}},
	}
	log, err := execute(t, app, archive)
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
}

// TestJQRejectsNonRegularFiles pins the regular-file input contract: filter
// files, variable files, and input files must be ordinary files. A writer-less
// FIFO would block an open forever, so the rejection must happen at the stat,
// before any open — the watchdog fails fast if a regression blocks again.
func TestJQRejectsNonRegularFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("mkfifo has no Windows equivalent")
	}
	app := appFor(t)
	for _, tc := range []struct{ name, script string }{
		{"input file", "exec mkfifo pipe.fifo\njq '.' pipe.fifo\n"},
		{"filter file", "exec mkfifo filter.jq\njq -n -f filter.jq\n"},
		{"rawfile", "exec mkfifo raw.txt\njq -n --rawfile v raw.txt '.'\n"},
		{"slurpfile", "exec mkfifo vals.json\njq -n --slurpfile v vals.json '.'\n"},
		{"device", "jq '.' /dev/null\n"},
		{"directory", "mkdir sub\njq '.' sub\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type outcome struct {
				log string
				err error
			}
			done := make(chan outcome, 1)
			go func() {
				log, err := execute(t, app, &testharness.Archive{Comment: []byte(tc.script)})
				done <- outcome{log, err}
			}()
			select {
			case got := <-done:
				if got.err == nil || !errors.Is(got.err, testscript.ErrUsage) {
					t.Fatalf("error = %v; want a terminal usage failure\n%s", got.err, got.log)
				}
				if !strings.Contains(got.err.Error(), "is not a regular file") {
					t.Errorf("error = %v; want the regular-file diagnostic", got.err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("jq initiation blocked on a non-regular file instead of rejecting it")
			}
		})
	}
}

// TestJQExtensionContract pins the extension's registry shape: the name, the
// absence of options, and that unregistering removes the command.
func TestJQExtensionContract(t *testing.T) {
	app := appFor(t)
	registered, ok := app.Extensions().Get(jq.Name)
	if !ok || registered.Name() != jq.Name {
		t.Fatalf("Get = %v, %v; want the registered jq extension", registered, ok)
	}
	if err := app.Extensions().Override(jq.Name); err == nil || !errors.Is(err, ext.ErrNotConfigurable) {
		t.Fatalf("Override error = %v; want ErrNotConfigurable", err)
	}
	app.Extensions().MustUnregister(jq.Name)
	if _, err := execute(t, app, &testharness.Archive{Comment: []byte("jq -n 1\n")}); err == nil ||
		!strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("error = %v; want the unknown jq command", err)
	}
}
