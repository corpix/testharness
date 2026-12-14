package testharness_test

import (
	"bufio"
	"bytes"
	"context"
	"strings"
	"testing"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/ext"
	"git.tatikoma.dev/corpix/testharness/ext/jq"
	"git.tatikoma.dev/corpix/testharness/ext/ns"

	"git.tatikoma.dev/corpix/testscript"
)

// runScript executes program against app's engine and returns the transcript.
// The state is always torn down.
func runScript(t *testing.T, app *testharness.App, program string) (string, error) {
	t.Helper()
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	state, err := testscript.NewState(context.Background(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := &strings.Builder{}
	execErr := engine.Execute(state, "script.txtar", bufio.NewReader(strings.NewReader(program)), log)
	closeErr := state.CloseAndWait(log)
	err = execErr
	if closeErr != nil {
		err = errors.Join(err, closeErr)
	}
	return log.String(), err
}

func TestRegisterCommands(t *testing.T) {
	app := newApp(t)

	reverse := testscript.Command(
		testscript.CmdUsage{
			Summary: "print the reversed text",
			Args:    "text...",
		},
		testscript.Handlers{Foreground: func(inv *testscript.Invocation) (testscript.Task, error) {
			text := []rune(strings.Join(inv.Args, " "))
			for i, j := 0, len(text)-1; i < j; i, j = i+1, j-1 {
				text[i], text[j] = text[j], text[i]
			}
			out := string(text) + "\n"
			return func(context.Context) (string, string, error) { return out, "", nil }, nil
		}},
	)
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Register("reverse", reverse); err != nil {
		t.Fatal(err)
	}

	log, err := runScript(t, app, "reverse 'hello'\nstdout '^olleh$'\n")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(log, "olleh") {
		t.Errorf("transcript = %q; want the reversed text", log)
	}

	if err := engine.Register("broken", nil); err == nil {
		t.Error("nil command registered without error")
	}
}

func TestRegisterConds(t *testing.T) {
	app := newApp(t)
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	cond := testscript.BoolCondition("always", true)
	if err := engine.RegisterCond("always", cond); err != nil {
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

// TestEngineExposesRegistration pins that materializing the engine installs
// the extensions and hands the engine out: registration then happens directly
// on the engine, and the registry is frozen.
func TestEngineExposesRegistration(t *testing.T) {
	app := newApp(t)
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	if engine == nil {
		t.Fatal("Engine() is nil")
	}
	if again, err := app.Engine(); err != nil || again != engine {
		t.Errorf("Engine() again = %v, %v; want the same engine", again, err)
	}
	cmd := testscript.Command(
		testscript.CmdUsage{Summary: "noop"},
		testscript.Handlers{Foreground: func(*testscript.Invocation) (testscript.Task, error) { return nil, nil }},
	)
	if err := engine.Register("noop", cmd); err != nil {
		t.Fatal(err)
	}
	if _, ok := engine.Lookup("noop"); !ok {
		t.Error("Lookup: command not found after Register")
	}
}

func TestStandardToolboxInstallsBuiltins(t *testing.T) {
	app := newApp(t)
	if _, ok := app.Extensions().Get(ns.Name); !ok {
		t.Fatal("the ns extension is not registered")
	}
	if _, ok := app.Extensions().Get(jq.Name); !ok {
		t.Fatal("the jq extension is not registered")
	}
	if got, want := strings.Join(app.Extensions().Names(), ","), "grpc,jq,ns"; got != want {
		t.Errorf("Names = %q; want %q", got, want)
	}
	// The jq extension contributes the match command's --jq mode without
	// becoming a second extension.
	if got, want := strings.Join(app.Extensions().MatcherNames(), ","), jq.Name; got != want {
		t.Errorf("MatcherNames = %q; want %q", got, want)
	}
	if _, ok := app.Extensions().Matchers()[jq.Name]; !ok {
		t.Error("Matchers lost the jq matcher")
	}
}

// TestMatchJQInStandardToolbox pins that the standard toolbox's match
// command recognizes --jq with no extra configuration.
func TestMatchJQInStandardToolbox(t *testing.T) {
	app := newApp(t)
	log, err := runScript(t, app, `match '{"ready":true}' do
    case --jq '.ready' do
        echo ready-branch
    end
end
stdout '^ready-branch$'
`)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(log, "ready-branch") {
		t.Errorf("transcript = %q; want the selected branch", log)
	}
}

func TestExtensionsUnregister(t *testing.T) {
	app := newApp(t)
	app.Extensions().MustUnregister(ns.Name)
	if app.Extensions().Unregister(ns.Name) {
		t.Error("Unregister reported true twice")
	}
	if _, err := runScript(
		t,
		app,
		"ns x exec true\n",
	); err == nil ||
		!strings.Contains(err.Error(), "unknown command") {
		t.Errorf("error = %v; want the unknown ns command", err)
	}
}

func TestExtensionsOverride(t *testing.T) {
	app := newApp(t)
	if err := app.Extensions().Override(ns.Name, ext.NSOptions(ns.WithDirectory(t.TempDir()))); err != nil {
		t.Fatalf("Override: %v", err)
	}
	// A failing override leaves the toolbox untouched and is an error, not a
	// panic.
	if err := app.Extensions().
		Override("missing", ext.NSOptions(ns.WithDirectory(t.TempDir()))); !errors.Is(
		err,
		ext.ErrNotFound,
	) {
		t.Errorf("Override error = %v; want ErrNotFound", err)
	}
}

func TestEngineFreezesExtensions(t *testing.T) {
	app := newApp(t)
	if _, err := app.Engine(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		r := recover()
		err, ok := r.(error)
		if !ok || !errors.Is(err, ext.ErrFrozen) {
			t.Fatalf("recover = %v; want ErrFrozen", r)
		}
	}()
	app.Extensions().Register(&frozenProbe{})
	t.Error("Register was accepted after materialization")
}

// frozenProbe is an extension that must never be registered: the registry is
// frozen in the test that uses it.
type frozenProbe struct{}

func (*frozenProbe) Name() string                     { return "frozen-probe" }
func (*frozenProbe) Install(*testscript.Engine) error { return nil }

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

// TestRegisterCustomMatcherThroughApp pins the README's distribution story:
// a distribution adds a matching mode through the application's registry,
// and the materialized match command recognizes it.
func TestRegisterCustomMatcherThroughApp(t *testing.T) {
	app := newApp(t)
	prefix := func(pattern string) (testscript.Predicate, error) {
		return func(_ context.Context, value string) (bool, error) {
			return strings.HasPrefix(value, pattern), nil
		}, nil
	}
	if err := app.Extensions().RegisterMatcher("prefix", prefix); err != nil {
		t.Fatalf("RegisterMatcher: %v", err)
	}
	log, err := runScript(t, app, `match wireguard0 do
    case --prefix wireguard do
        echo prefixed
    end
end
stdout '^prefixed$'
`)
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !strings.Contains(log, "prefixed") {
		t.Errorf("transcript = %q; want the selected branch", log)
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
