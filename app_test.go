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
	app := testharness.New()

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
	if err := app.RegisterCommands(map[string]testharness.Cmd{"reverse": reverse}); err != nil {
		t.Fatal(err)
	}

	log, err := runScript(t, app, "reverse 'hello'\nstdout '^olleh$'\n")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(log, "olleh") {
		t.Errorf("transcript = %q; want the reversed text", log)
	}

	if err := app.RegisterCommands(map[string]testharness.Cmd{"broken": nil}); err == nil {
		t.Error("nil command registered without error")
	}
}

func TestRegisterConds(t *testing.T) {
	app := testharness.New()
	cond := testscript.BoolCondition("always", true)
	if err := app.RegisterConds(map[string]testharness.Cond{"always": cond}); err != nil {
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
	app := testharness.New()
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

func TestRegisterSubcommands(t *testing.T) {
	app := testharness.New()
	action := func(context.Context, *testharness.Subcommand) error { return nil }

	first := &testharness.Subcommand{Name: "first", Action: action}
	if err := app.RegisterSubcommands(first); err != nil {
		t.Fatal(err)
	}
	for _, dup := range []*testharness.Subcommand{
		{Name: "first", Action: action},
		{Name: "other", Aliases: []string{"first"}, Action: action},
	} {
		if err := app.RegisterSubcommands(dup); err == nil {
			t.Errorf("RegisterSubcommands(%+v): duplicate accepted", dup)
		}
	}
	if err := app.RegisterSubcommands(nil); err == nil {
		t.Error("nil subcommand accepted")
	}
	if err := app.RegisterSubcommands(&testharness.Subcommand{Action: action}); err == nil {
		t.Error("unnamed subcommand accepted")
	}

	// The standard run subcommand stays first, consumer subcommands follow.
	var names []string
	for _, sub := range app.Cli.Commands {
		names = append(names, sub.Name)
	}
	if len(names) != 2 || names[0] != "run" || names[1] != "first" {
		t.Errorf("commands = %v; want [run first]", names)
	}
}

// TestStandardToolboxPins that New registers enough of the engine defaults to
// run a script with no setup: the toolbox is the application's baseline.
func TestStandardToolbox(t *testing.T) {
	app := testharness.New()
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

// TestStdoutStderrDefaults pins the stream defaults: transcripts go to Stdout,
// and Stderr stays quiet for a passing run.
func TestStdoutStderrDefaults(t *testing.T) {
	stdout := &bytes.Buffer{}
	stderr := &bytes.Buffer{}
	app := testharness.New()
	app.Stdout, app.Stderr = stdout, stderr

	if err := app.RunScript(context.Background(), &testharness.Run{
		Script:  &testharness.Archive{Comment: []byte("echo hi\n")},
		Workdir: t.TempDir(),
	}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "> echo hi") {
		t.Errorf("stdout = %q; want the transcript", stdout.String())
	}
	if stderr.Len() != 0 {
		t.Errorf("stderr = %q; want it empty", stderr.String())
	}
}
