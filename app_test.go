package testharness_test

import (
	"bufio"
	"bytes"
	"context"
	stderrors "errors"
	"strings"
	"testing"

	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testscript"
)

// runScript executes program against app's engine and returns the transcript.
// The state is always torn down.
func runScript(t *testing.T, app *testharness.App, program string) (string, error) {
	t.Helper()
	state, err := testscript.NewState(context.Background(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := &strings.Builder{}
	execErr := app.Engine().Execute(state, "script.txtar", bufio.NewReader(strings.NewReader(program)), log)
	closeErr := state.CloseAndWait(log)
	err = execErr
	if closeErr != nil {
		err = stderrors.Join(err, closeErr)
	}
	return log.String(), err
}

func TestRegisterCommands(t *testing.T) {
	app := newApp(t)

	reverse := testscript.Command(
		testscript.CmdUsage{Summary: "print the reversed text", Args: "text..."},
		func(inv *testscript.Invocation) (testscript.Task, error) {
			text := []rune(strings.Join(inv.Args, " "))
			for i, j := 0, len(text)-1; i < j; i, j = i+1, j-1 {
				text[i], text[j] = text[j], text[i]
			}
			out := string(text) + "\n"
			return func(context.Context) (string, string, error) { return out, "", nil }, nil
		})
	if err := app.Engine().Register("reverse", reverse); err != nil {
		t.Fatal(err)
	}

	log, err := runScript(t, app, "reverse 'hello'\nstdout '^olleh$'\n")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(log, "olleh") {
		t.Errorf("transcript = %q; want the reversed text", log)
	}

	if err := app.Engine().Register("broken", nil); err == nil {
		t.Error("nil command registered without error")
	}
}

func TestRegisterConds(t *testing.T) {
	app := newApp(t)
	cond := testscript.BoolCondition("always", true)
	if err := app.Engine().RegisterCond("always", cond); err != nil {
		t.Fatal(err)
	}

	// The condition guards a command, and the engine defaults are registered:
	// nothing needs to be set up to run echo.
	log, err := runScript(t, app, "[always] echo guarded\nstdout '^guarded$'\n")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(log, "guarded") {
		t.Errorf("transcript = %q; want the guarded command", log)
	}
}

func TestEngineExposesRegistration(t *testing.T) {
	app := newApp(t)
	if app.Engine() == nil {
		t.Fatal("Engine() is nil")
	}
	cmd := testscript.Command(testscript.CmdUsage{Summary: "noop"}, func(*testscript.Invocation) (testscript.Task, error) { return nil, nil })
	if err := app.Engine().Register("noop", cmd); err != nil {
		t.Fatal(err)
	}
	if _, ok := app.Engine().Lookup("noop"); !ok {
		t.Error("Lookup: command not found after Register")
	}
}

func TestSubcommandCollisions(t *testing.T) {
	for _, dup := range []*testharness.Subcommand{
		{Name: "run"},
		{Name: "other", Aliases: []string{"config"}},
		{Name: "other", Aliases: []string{"other"}},
		{},
		nil,
	} {
		cli := testharness.NewCLI(testharness.CLIOptions[testharness.Config]{
			Subcommands: []func() *testharness.Subcommand{func() *testharness.Subcommand { return dup }},
		})
		if err := cli.Run(context.Background(), nil); err == nil {
			t.Errorf("invalid command accepted: %+v", dup)
		}
	}
}

// TestStandardToolboxPins that New registers enough of the engine defaults to
// run a script with no setup: the toolbox is the application's baseline.
func TestStandardToolbox(t *testing.T) {
	app := newApp(t)
	log, err := runScript(t, app, "mkdir dir\nexists dir\necho done\nstdout '^done$'\n")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	for _, want := range []string{"> mkdir dir", "> exists dir", "> echo done"} {
		if !strings.Contains(log, want) {
			t.Errorf("transcript = %q; want %q", log, want)
		}
	}
}

func TestRunTranscriptWriter(t *testing.T) {
	stdout := &bytes.Buffer{}
	app := newApp(t)

	if _, err := app.RunScript(context.Background(), &testharness.Run{
		Script:  &testharness.Archive{Comment: []byte("echo hi\n")},
		Workdir: t.TempDir(),
		Log:     stdout,
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "> echo hi") {
		t.Errorf("stdout = %q; want the transcript", stdout.String())
	}
}

func newApp(t *testing.T) *testharness.App {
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
