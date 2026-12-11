package testharness_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
)

// inProcess runs args through the application's CLI and returns the streams.
func inProcess(t *testing.T, app *testharness.App, args ...string) (stdout, stderr *bytes.Buffer, err error) {
	t.Helper()
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	app.Stdout, app.Stderr = stdout, stderr
	err = app.Run(context.Background(), args)
	return stdout, stderr, err
}

func TestRunHelp(t *testing.T) {
	app := testharness.New()

	// A bare invocation shows the help and passes.
	stdout, stderr, err := inProcess(t, app)
	if err != nil {
		t.Fatalf("bare invocation: %v", err)
	}
	if !strings.Contains(stdout.String(), "run") {
		t.Errorf("stdout = %q; want the command list", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q; want it empty", stderr.String())
	}

	stdout, stderr, err = inProcess(t, app, "--help")
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	if !strings.Contains(stdout.String(), "run") {
		t.Errorf("--help stdout = %q; want the command list", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("--help stderr = %q; want it empty", stderr.String())
	}

	stdout, _, err = inProcess(t, app, "run", "--help")
	if err != nil {
		t.Fatalf("run --help: %v", err)
	}
	if !strings.Contains(stdout.String(), "-work") || !strings.Contains(stdout.String(), "script") {
		t.Errorf("run --help stdout = %q; want flags and the script argument", stdout.String())
	}
}

func TestRunUsageErrors(t *testing.T) {
	app := testharness.New()

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"unknown command", []string{"bogus"}, `unknown command "bogus"`},
		{"run without a script", []string{"run"}, "exactly one script"},
		{"run with two scripts", []string{"run", "a", "b"}, "exactly one script"},
		{"missing script file", []string{"run", filepath.Join(t.TempDir(), "missing.txtar")}, "no such file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := inProcess(t, app, tc.args...)
			if err == nil {
				t.Fatalf("Run(%v) passed", tc.args)
			}
			// Invocation errors are StatusErrors: the process exits with the
			// invocation-error status. Diagnostics are Main's job.
			var coded *testharness.StatusError
			if !errors.As(err, &coded) || coded.Status != testharness.StatusUsage {
				t.Errorf("error = %v; want exit status %d", err, testharness.StatusUsage)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v; want %q", err, tc.want)
			}
		})
	}

	// Flag mistakes print urfave's diagnostic to stderr and the help text to
	// stdout, like the framework's own default.
	stdout, stderr, err := inProcess(t, app, "run", "-nope")
	if err == nil {
		t.Fatal("unknown flag accepted")
	}
	if !strings.Contains(stderr.String(), "Incorrect Usage") {
		t.Errorf("stderr = %q; want the usage diagnostic", stderr.String())
	}
	if !strings.Contains(stdout.String(), "--work") {
		t.Errorf("stdout = %q; want the help text", stdout.String())
	}
}

func TestRunExecutesScript(t *testing.T) {
	app := testharness.New()
	app.Engine().Quiet = true

	fixture := filepath.Join(t.TempDir(), "hello.txtar")
	if err := os.WriteFile(fixture, []byte("# hello\n\necho 'hello, world'\nstdout '^hello, world$'\n"), 0666); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := inProcess(t, app, "run", "-C", t.TempDir(), fixture)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	// Quiet drops passing sections: the transcript of a passing script stays
	// out of the output.
	if strings.Contains(stdout.String(), "> echo") {
		t.Errorf("stdout = %q; want no transcript of passing sections", stdout.String())
	}

	if err := os.WriteFile(fixture, []byte("# fail\n\nexec false\n"), 0666); err != nil {
		t.Fatal(err)
	}
	stdout, _, err = inProcess(t, app, "run", fixture)
	if err == nil {
		t.Fatal("failing script passed")
	}
	// A script failure maps to the failure status even when its cause is a
	// subprocess exit: the child's status is the script's business.
	var coded *testharness.StatusError
	if errors.As(err, &coded) {
		t.Errorf("script failure carries an exit code: %v", err)
	}
	// A failing section still prints its transcript.
	if !strings.Contains(stdout.String(), "> exec false") {
		t.Errorf("stdout = %q; want the failing section", stdout.String())
	}
}
