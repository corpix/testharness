package cli_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/cli"

	"git.tatikoma.dev/corpix/testscript"
)

// inProcess runs args through the application's CLI and returns the streams.
func inProcess(t *testing.T, args ...string) (stdout, stderr *bytes.Buffer, err error) {
	t.Helper()
	stdout, stderr = &bytes.Buffer{}, &bytes.Buffer{}
	app := cli.New(cli.Options[testharness.Config]{Stdout: stdout, Stderr: stderr})
	err = app.Run(context.Background(), args)
	return stdout, stderr, err
}

func TestConsoleModes(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, header := range []string{"", "# section\n"} {
		write(t, "pass.txtar", header+"echo ok\nstdout '^ok$'\n")
		write(t, "fail.txtar", header+"echo ok\nstdout '^bad$'\n")
		write(t, "stop.txtar", header+"stop 'finished early'\necho unreachable\n")
		// GOOS tags are deterministic independently of the test host.
		write(t, "skip.txtar", header+"[GOOS:never-a-platform] echo x\n")
		write(t, "expect.txtar", header+"[GOOS:never-a-platform] echo x\n! exec false\n? exec false\n")
		for _, tt := range []struct {
			args []string
			out  string
			fail bool
		}{
			{[]string{"pass.txtar"}, "PASS pass.txtar (<time>)\n", false},
			{[]string{"-q", "pass.txtar"}, "", false},
			{[]string{"-v", "pass.txtar"}, header + "> echo ok\n[stdout]\nok\n> stdout '^ok$'\nmatched: ok\nPASS pass.txtar (<time>)\n", false},
			{[]string{"skip.txtar"}, "SKIP skip.txtar (<time>)\n", false},
			{[]string{"-q", "skip.txtar"}, "", false},
			{[]string{"stop.txtar"}, "PASS stop.txtar (<time>)\n  finished early\n", false},
			{[]string{"-q", "stop.txtar"}, "", false},
			{[]string{"-q", "fail.txtar"}, "", true},
			{[]string{"-v", "expect.txtar"}, header + "> [GOOS:never-a-platform] echo x\n[condition not met]\n" +
				"> ! exec false\n[expected failure] exit status 1\n> ? exec false\n[tolerated failure] exit status 1\nPASS expect.txtar (<time>)\n", false},
		} {
			stdout, stderr, err := inProcess(t, append([]string{"run"}, tt.args...)...)
			out := regexp.MustCompile(`\((?:\d+m)?\d+(?:\.\d+)?(?:ms|s)\)`).
				ReplaceAllString(stdout.String(), "(<time>)")
			if (err != nil) != tt.fail || out != tt.out {
				t.Errorf(
					"%q %v: stdout=%q stderr=%q error=%v; want stdout=%q",
					header,
					tt.args,
					stdout,
					stderr,
					err,
					tt.out,
				)
			}
			if tt.fail {
				if !strings.HasPrefix(
					stderr.String(),
					header+"> echo ok\n[stdout]\nok\n> stdout '^bad$'\nFAIL fail.txtar",
				) ||
					!strings.Contains(stderr.String(), "no match") {
					t.Errorf("failing section and summary missing: %q", stderr)
				}
			} else if stderr.Len() != 0 {
				t.Errorf("unexpected stderr: %q", stderr)
			}
		}
	}
}

func TestSubcommandCollisions(t *testing.T) {
	for _, dup := range []*cli.Subcommand{
		{Name: "run"},
		{Name: "other", Aliases: []string{"config"}},
		{Name: "other", Aliases: []string{"other"}},
		{},
		nil,
	} {
		app := cli.New(cli.Options[testharness.Config]{
			Subcommands: []func() *cli.Subcommand{func() *cli.Subcommand { return dup }},
		})
		if err := app.Run(context.Background(), nil); err == nil {
			t.Errorf("invalid command accepted: %+v", dup)
		}
	}
}

type chunks chan string

func (c chunks) Write(p []byte) (int, error) {
	c <- string(p)
	return len(p), nil
}

func TestVerboseStreamsBeforeCommandReturns(t *testing.T) {
	release := make(chan struct{})
	stdout := make(chunks, 16)
	app := cli.New(cli.Options[testharness.Config]{
		Stdout: stdout,
		Configure: func(app *testharness.App, _ *testharness.Config) error {
			engine, err := app.Engine()
			if err != nil {
				return err
			}
			return engine.Register(
				"hold",
				testscript.Command(
					testharness.CmdUsage{},
					testscript.Handlers{Foreground: func(*testharness.Invocation) (testharness.Task, error) {
						<-release
						return nil, nil
					}},
				),
			)
		},
	})
	script := filepath.Join(t.TempDir(), "script.txtar")
	write(t, script, "hold\n")
	done := make(chan error, 1)
	go func() { done <- app.Run(context.Background(), []string{"run", "-v", script}) }()
	t.Cleanup(func() {
		close(release)
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(5 * time.Second):
			t.Error("run did not finish")
		}
	})
	select {
	case got := <-stdout:
		if got != "> hold\n" {
			t.Errorf("first transcript chunk = %q", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no progress while the command was blocked")
	}
}

func TestPresentationKeepsCapturedBytes(t *testing.T) {
	t.Chdir(t.TempDir())
	const data = "\x1b[31mred"
	write(t, "capture.txtar", "checkcapture\nraw\nstdout '^"+regexp.QuoteMeta(data)+"$'\n")
	var stdout, stderr bytes.Buffer
	cli := cli.New(cli.Options[testharness.Config]{
		Stdout: &stdout, Stderr: &stderr,
		Configure: func(app *testharness.App, _ *testharness.Config) error {
			engine, err := app.Engine()
			if err != nil {
				return err
			}
			if err := engine.Register(
				"raw",
				testscript.Command(
					testharness.CmdUsage{},
					testscript.Handlers{Foreground: func(*testharness.Invocation) (testharness.Task, error) {
						return func(context.Context) (string, string, error) { return data, "kept separately", nil }, nil
					}},
				),
			); err != nil {
				return err
			}
			return engine.Register(
				"checkcapture",
				testscript.Command(
					testharness.CmdUsage{},
					testscript.Handlers{Foreground: func(inv *testharness.Invocation) (testharness.Task, error) {
						res := inv.Invoke(testharness.Call{Name: "raw", CaptureOutput: true})
						if res.Err != nil || res.Stdout != data || res.Stderr != "kept separately" {
							return nil, errors.Errorf("unexpected capture: %+v", res)
						}
						return nil, nil
					}},
				),
			)
		},
	})
	for _, args := range [][]string{{"run", "-v", "capture.txtar"}, {"run", "-q", "capture.txtar"}} {
		stdout.Reset()
		if err := cli.Run(t.Context(), args); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, &stderr)
		}
		if strings.ContainsRune(stdout.String(), '\x1b') {
			t.Fatalf("raw terminal control reached output: %q", &stdout)
		}
		if args[1] == "-q" && stdout.Len() != 0 {
			t.Errorf("quiet invocation leaked previous flag: %q", &stdout)
		}
	}
}

func TestQuietShowsTeardownFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "script.txtar")
	write(t, path, "broken &worker\n# successful section\necho done\n")
	var stdout, stderr bytes.Buffer
	app := cli.New(cli.Options[testharness.Config]{
		Stdout: &stdout, Stderr: &stderr,
		Configure: func(app *testharness.App, _ *testharness.Config) error {
			engine, err := app.Engine()
			if err != nil {
				return err
			}
			return engine.Register(
				"broken",
				testscript.Command(
					testharness.CmdUsage{},
					testscript.Both(func(*testharness.Invocation) (testharness.Task, error) {
						return func(ctx context.Context) (string, string, error) {
							<-ctx.Done()
							return "", "join detail", testscript.OperationFailed(errors.New("join failed"))
						}, nil
					}),
				),
			)
		},
	})
	err := app.Run(t.Context(), []string{"run", "-q", path})
	if err == nil || stdout.Len() != 0 || !strings.Contains(stderr.String(), "[background worker completed] fail") ||
		!strings.Contains(stderr.String(), "join detail") || !strings.Contains(stderr.String(), "FAIL "+path) ||
		strings.Contains(stderr.String(), "successful section") {
		t.Errorf("stdout=%q stderr=%q error=%v", &stdout, &stderr, err)
	}
}

func TestIncompleteShutdownKeepsWorkdir(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	path := filepath.Join(dir, "script.txtar")
	write(t, path, "stuck &worker\n-- input.txt --\nresource\n")
	release := make(chan struct{})
	defer close(release)
	var workdir string
	var stdout, stderr bytes.Buffer
	app := cli.New(cli.Options[testharness.Config]{
		Stdout: &stdout, Stderr: &stderr,
		Configure: func(app *testharness.App, _ *testharness.Config) error {
			engine, err := app.Engine()
			if err != nil {
				return err
			}
			return engine.Register(
				"stuck",
				testscript.Command(
					testharness.CmdUsage{},
					testscript.Both(func(inv *testscript.Invocation) (testharness.Task, error) {
						workdir = inv.State.Getwd()
						inv.State.ShutdownTimeout = 20 * time.Millisecond
						return func(context.Context) (string, string, error) {
							<-release
							return "", "", nil
						}, nil
					}),
				),
			)
		},
	})
	err := app.Run(t.Context(), []string{"run", path})
	if !errors.Is(err, testscript.ErrShutdownIncomplete) || stdout.Len() != 0 ||
		!strings.Contains(stderr.String(), "WORK="+workdir+" (retained after incomplete shutdown)") {
		t.Errorf("stdout=%q stderr=%q error=%v", &stdout, &stderr, err)
	}
	if data, err := os.ReadFile(filepath.Join(workdir, "input.txt")); err != nil || string(data) != "resource\n" {
		t.Errorf("working file while task is active = %q, %v", data, err)
	}
}

func TestRunHelp(t *testing.T) {
	// A bare invocation shows the help and passes.
	stdout, stderr, err := inProcess(t)
	if err != nil {
		t.Fatalf("bare invocation: %v", err)
	}
	if !strings.Contains(stdout.String(), "run") {
		t.Errorf("stdout = %q; want the command list", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q; want it empty", stderr.String())
	}

	stdout, stderr, err = inProcess(t, "--help")
	if err != nil {
		t.Fatalf("--help: %v", err)
	}
	if !strings.Contains(stdout.String(), "run") {
		t.Errorf("--help stdout = %q; want the command list", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("--help stderr = %q; want it empty", stderr.String())
	}

	stdout, _, err = inProcess(t, "-c", "/nonexistent", "run", "--help")
	if err != nil {
		t.Fatalf("run --help: %v", err)
	}
	if !strings.Contains(stdout.String(), "-work") || !strings.Contains(stdout.String(), "script") {
		t.Errorf("run --help stdout = %q; want flags and the script argument", stdout.String())
	}
}

func TestRunUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"unknown command", []string{"bogus"}, `unknown command "bogus"`},
		{"run without a script", []string{"run"}, "exactly one SCRIPT"},
		{"run with two scripts", []string{"run", "a", "b"}, "exactly one SCRIPT"},
		{"conflicting verbosity", []string{"run", "-v", "-q", "foo"}, "cannot be combined"},
		{"missing script file", []string{"run", filepath.Join(t.TempDir(), "missing.txtar")}, "no such file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, _, err := inProcess(t, tc.args...)
			if err == nil {
				t.Fatalf("Run(%v) passed", tc.args)
			}
			// Invocation errors are StatusErrors: the process exits with the
			// invocation-error status. Diagnostics are Main's job.
			var coded *cli.StatusError
			if !errors.As(err, &coded) || coded.Status != cli.StatusUsage {
				t.Errorf("error = %v; want exit status %d", err, cli.StatusUsage)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error = %v; want %q", err, tc.want)
			}
		})
	}

	stdout, stderr, err := inProcess(t, "run", "-nope")
	if err == nil || !strings.Contains(err.Error(), "flag provided but not defined") {
		t.Fatal("unknown flag accepted")
	}
	if stdout.Len() != 0 || stderr.Len() != 0 {
		t.Errorf("unexpected output: stdout %q, stderr %q", stdout, stderr)
	}
}

func TestRunExecutesScript(t *testing.T) {
	fixture := filepath.Join(t.TempDir(), "hello.txtar")
	if err := os.WriteFile(
		fixture,
		[]byte("# hello\n\necho 'hello, world'\nstdout '^hello, world$'\n"),
		0o666,
	); err != nil {
		t.Fatal(err)
	}
	stdout, _, err := inProcess(t, "run", "-C", t.TempDir(), fixture)
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	// Quiet drops passing sections: the transcript of a passing script stays
	// out of the output.
	if strings.Contains(stdout.String(), "> echo") {
		t.Errorf("stdout = %q; want no transcript of passing sections", stdout.String())
	}

	if err := os.WriteFile(fixture, []byte("# fail\n\nexec false\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := inProcess(t, "run", fixture)
	if err == nil {
		t.Fatal("failing script passed")
	}
	// A script failure maps to the failure status even when its cause is a
	// subprocess exit: the child's status is the script's business.
	var coded *cli.StatusError
	if errors.As(err, &coded) {
		t.Errorf("script failure carries an exit code: %v", err)
	}
	// A failing section still prints its transcript.
	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "> exec false") {
		t.Errorf("stdout = %q, stderr = %q; want the failing section on stderr", stdout, stderr)
	}
}
