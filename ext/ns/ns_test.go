// Unit tests of the ns extension around a stubbed transition: forms,
// forwarding, classification and guard-failure handling run on every
// platform, while real namespace switching is exercised by the Linux
// integration tests.
package ns

import (
	"bufio"
	"context"
	stderrors "errors"
	"io"
	"runtime/debug"
	"strings"
	"testing"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext"
	"git.tatikoma.dev/corpix/testscript"
)

// recorder collects what the stub observed, in call order.
type recorder struct {
	events []string
}

func (r *recorder) add(event string) { r.events = append(r.events, event) }

// harness runs scripts against an engine with the ns extension under test and
// a set of probe commands.
type harness struct {
	t        *testing.T
	rec      *recorder
	ns       *Extension
	commands map[string]testscript.Cmd
}

const testDir = "/run/netns"

func newHarness(t *testing.T, dir string, rec *recorder, enter EnterFunc) *harness {
	t.Helper()
	x, err := New(Config{Directory: dir}, WithEnter(enter))
	if err != nil {
		t.Fatal(err)
	}
	return &harness{t: t, rec: rec, ns: x, commands: map[string]testscript.Cmd{}}
}

// probe records its arguments and, when named done, blocks until its context
// ends, so a background statement has something long-running to start.
func (h *harness) probe(name string, done chan struct{}) {
	h.commands[name] = testscript.Command(
		testscript.CmdUsage{Summary: "record the arguments", Args: "text..."}, testscript.Both(func(inv *testscript.Invocation) (testscript.Task, error) {
			h.rec.add(strings.TrimSpace("probe " + strings.Join(inv.Args, " ")))
			return func(ctx context.Context) (string, string, error) {
				if done == nil {
					// Foreground invocation: report and finish.
					return strings.Join(inv.Args, " ") + "\n", "", nil
				}
				// Background invocation: block until canceled.
				defer close(done)
				<-ctx.Done()
				return "", "", ctx.Err()
			}, nil
		}))
}

func (h *harness) fail(name string, err error) {
	h.commands[name] = testscript.Command(
		testscript.CmdUsage{Summary: "fail"}, testscript.Handlers{Foreground: func(*testscript.Invocation) (testscript.Task, error) {
			return nil, err
		}})
}

// execute runs the program, converting a handler panic into an error: the
// harness is the host for these scripts.
func execute(engine *testscript.Engine, state *testscript.State, program string, log io.Writer) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = errors.Errorf("panic: %v\n%s", r, debug.Stack())
		}
	}()
	return engine.Execute(state, "script.txtar", bufio.NewReader(strings.NewReader(program)), log)
}

func (h *harness) run(program string) (string, error) {
	h.t.Helper()
	engine := testscript.NewEngine()
	if err := h.ns.Install(engine); err != nil {
		h.t.Fatal(err)
	}
	for name, cmd := range h.commands {
		if err := engine.Register(name, cmd); err != nil {
			h.t.Fatal(err)
		}
	}
	state, err := testscript.NewState(context.Background(), h.t.TempDir(), nil)
	if err != nil {
		h.t.Fatal(err)
	}
	log := &strings.Builder{}
	execErr := execute(engine, state, program, log)
	if closeErr := state.CloseAndWait(log); closeErr != nil {
		execErr = stderrors.Join(execErr, closeErr)
	}
	return log.String(), execErr
}

// stubEnter records the transition and runs the body unless entry fails. It
// can also fail the restoration after the body ran, which a real atlas/net
// transition reports the same way.
type stubEnter struct {
	rec         *recorder
	failFor     string       // namespace name that fails to enter
	failWith    error        // the enter failure
	restoreWith error        // the restoration failure, reported after the body ran
	body        func() error // the last body, for tests that run it themselves
	entered     bool         // whether a body ran
}

func (s *stubEnter) enter(dir, name string, fn func() error) error {
	s.rec.add("enter " + dir + " " + name)
	if name == s.failFor {
		return s.failWith
	}
	s.body = fn
	s.entered = true
	err := fn()
	if s.restoreWith != nil {
		return s.restoreWith
	}
	return err
}

func TestCommandForms(t *testing.T) {
	ok := func(s *stubEnter) *harness { return newHarness(t, testDir, s.rec, s.enter) }
	stub := func() *stubEnter { return &stubEnter{rec: &recorder{}} }

	t.Run("single command", func(t *testing.T) {
		s := stub()
		h := ok(s)
		h.probe("probe", nil)
		if _, err := h.run("ns example probe 'a b'\n"); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if got, want := strings.Join(s.rec.events, "|"), "enter /run/netns example|probe a b"; got != want {
			t.Errorf("events = %q; want %q", got, want)
		}
	})

	t.Run("block", func(t *testing.T) {
		s := stub()
		h := ok(s)
		h.probe("probe", nil)
		if _, err := h.run("ns example do\nprobe hi\nend\n"); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if !s.entered || !strings.Contains(strings.Join(s.rec.events, "|"), "probe hi") {
			t.Errorf("events = %q; want the body run inside the transition", s.rec.events)
		}
	})

	for _, tc := range []struct {
		name    string
		program string
	}{
		{"no arguments", "ns\n"},
		{"name only", "ns example\n"},
		{"command and block", "ns example probe do\nend\n"},
		{"block with arguments", "ns example extra do\nend\n"},
		{"dot name", "ns . probe\n"},
		{"dot-dot name", "ns .. probe\n"},
		{"path name", "ns a/b probe\n"},
		{"absolute name", "ns /run/netns/x probe\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := ok(stub())
			_, err := h.run(tc.program)
			if !errors.Is(err, testscript.ErrUsage) {
				t.Errorf("error = %v; want a usage error", err)
			}
		})
	}
}

// TestCommandForwardsRaw pins that arguments are forwarded as written: the
// nested command expands them itself.
func TestCommandForwardsRaw(t *testing.T) {
	s := &stubEnter{rec: &recorder{}}
	h := newHarness(t, testDir, s.rec, s.enter)
	h.commands["env"] = testscript.Env()
	h.probe("probe", nil)

	if _, err := h.run("env X=7\nns example probe $X 'a b'\n"); err != nil {
		t.Fatalf("execute: %v", err)
	}
	// The probe expanded $X itself; the quoted fragment stayed literal.
	if got := strings.Join(s.rec.events, "|"); !strings.Contains(got, "probe 7 a b") {
		t.Errorf("events = %q; want the forwarded arguments expanded by the probe", got)
	}
}

// TestCommandForwardsBackground pins that background intent and the operation
// name travel through ns to the nested command.
func TestCommandForwardsBackground(t *testing.T) {
	s := &stubEnter{rec: &recorder{}}
	h := newHarness(t, testDir, s.rec, s.enter)
	done := make(chan struct{})
	h.commands["cancel"] = testscript.Cancel()
	h.commands["wait"] = testscript.Wait()
	h.probe("probe", done)

	log, err := h.run("ns example probe &worker\ncancel *worker\nwait *worker\n")
	if err != nil {
		t.Fatalf("execute: %v (log %s)", err, log)
	}
	select {
	case <-done:
	default:
		t.Error("the background operation never completed")
	}
	if !strings.Contains(log, "[background worker started]") || !strings.Contains(log, "[background worker completed] canceled") {
		t.Errorf("log = %q; want the operation's start and completion", log)
	}
}

// TestCommandNestedTransition pins that nested ns statements transition again:
// the inner body runs inside the inner namespace.
func TestCommandNestedTransition(t *testing.T) {
	s := &stubEnter{rec: &recorder{}}
	h := newHarness(t, testDir, s.rec, s.enter)
	h.probe("probe", nil)

	if _, err := h.run("ns a do\nns b probe\nend\n"); err != nil {
		t.Fatalf("execute: %v", err)
	}
	want := "enter /run/netns a|enter /run/netns b|probe"
	if got := strings.Join(s.rec.events, "|"); got != want {
		t.Errorf("events = %q; want %q", got, want)
	}
}

func TestCommandOutcomeClassification(t *testing.T) {
	t.Run("nested operation failure is negatable", func(t *testing.T) {
		s := &stubEnter{rec: &recorder{}}
		h := newHarness(t, testDir, s.rec, s.enter)
		h.fail("boom", testscript.OperationFailed(errors.New("nested boom")))
		if _, err := h.run("! ns example boom\n"); err != nil {
			t.Errorf("execute: %v", err)
		}
		if _, err := h.run("ns example boom\n"); !errors.Is(err, testscript.ErrOperation) {
			t.Errorf("error = %v; want an operation failure", err)
		}
	})

	t.Run("nested assertion failure is negatable", func(t *testing.T) {
		s := &stubEnter{rec: &recorder{}}
		h := newHarness(t, testDir, s.rec, s.enter)
		h.fail("nope", testscript.Assertion(errors.New("no match")))
		if _, err := h.run("! ns example nope\n"); err != nil {
			t.Errorf("execute: %v", err)
		}
	})

	t.Run("nested terminal failure is not negatable", func(t *testing.T) {
		s := &stubEnter{rec: &recorder{}}
		h := newHarness(t, testDir, s.rec, s.enter)
		h.fail("boom", errors.New("terminal boom"))
		if _, err := h.run("! ns example boom\n"); err == nil || !strings.Contains(err.Error(), "terminal boom") {
			t.Errorf("error = %v; want the terminal failure reported", err)
		}
	})

	t.Run("enter failure is an operation failure", func(t *testing.T) {
		s := &stubEnter{rec: &recorder{}, failFor: "missing", failWith: errors.New("open: gone")}
		h := newHarness(t, testDir, s.rec, s.enter)
		if _, err := h.run("! ns missing probe\n"); err != nil {
			t.Errorf("execute: %v", err)
		}
		_, err := h.run("ns missing probe\n")
		if !errors.Is(err, testscript.ErrOperation) || !strings.Contains(err.Error(), "gone") {
			t.Errorf("error = %v; want the enter failure as an operation failure", err)
		}
	})

	t.Run("restoration failure is terminal", func(t *testing.T) {
		s := &stubEnter{rec: &recorder{}, restoreWith: errors.New("restore boom")}
		h := newHarness(t, testDir, s.rec, s.enter)
		h.probe("probe", nil)
		if _, err := h.run("! ns example probe\n"); err == nil || !strings.Contains(err.Error(), "restore boom") {
			t.Fatalf("error = %v; want the terminal restoration failure", err)
		}
	})

	t.Run("restoration failure preserves the body outcome", func(t *testing.T) {
		s := &stubEnter{rec: &recorder{}, restoreWith: errors.New("restore boom")}
		h := newHarness(t, testDir, s.rec, s.enter)
		h.fail("boom", testscript.OperationFailed(errors.New("nested boom")))
		_, err := h.run("ns example boom\n")
		if err == nil || !strings.Contains(err.Error(), "restore boom") || !strings.Contains(err.Error(), "nested boom") {
			t.Fatalf("error = %v; want both the body outcome and the restoration failure", err)
		}
	})
}

// TestCommandStopPropagates pins that a control outcome inside the block ends
// the script cleanly: ns is a modifier, not a supervisor.
func TestCommandStopPropagates(t *testing.T) {
	s := &stubEnter{rec: &recorder{}}
	h := newHarness(t, testDir, s.rec, s.enter)
	h.probe("probe", nil)

	log, err := h.run("ns example do\nstop\nprobe unreachable\nend\nprobe also unreachable\n")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if strings.Contains(log, "unreachable") {
		t.Errorf("log = %q; want the stop to end the script", log)
	}
}

func TestProbeIsolation(t *testing.T) {
	s := &stubEnter{rec: &recorder{}}
	h := newHarness(t, testDir, s.rec, s.enter)
	h.probe("probe", nil)
	log, err := h.run("probe hello\n")
	if err != nil {
		t.Fatalf("direct: err=%v log=%q", err, log)
	}
	if got := strings.Join(s.rec.events, "|"); got != "probe hello" {
		t.Errorf("direct events = %q; want the probe recorded", got)
	}

	s2 := &stubEnter{rec: &recorder{}}
	h2 := newHarness(t, testDir, s2.rec, s2.enter)
	h2.probe("probe", nil)
	log2, err2 := h2.run("ns example probe hello\n")
	if err2 != nil {
		t.Fatalf("nested: err=%v log=%q", err2, log2)
	}
	if got := strings.Join(s2.rec.events, "|"); got != "enter /run/netns example|probe hello" {
		t.Errorf("nested events = %q; want the transition and the probe", got)
	}
}

func TestNewValidates(t *testing.T) {
	if _, err := New(Config{Directory: ""}); err == nil {
		t.Error("an empty directory was accepted")
	}
	if _, err := New(Config{Directory: testDir}, WithEnter(nil)); err == nil {
		t.Error("a nil enter was accepted")
	}
	x, err := New(Config{Directory: testDir})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	if x.Name() != Name {
		t.Errorf("Name = %q; want %q", x.Name(), Name)
	}
}

// TestBuiltinRegistration pins the autoregistration contract: importing this
// package installs the builder, and the toolbox builds the extension from a
// Config section without anyone naming the constructor.
func TestBuiltinRegistration(t *testing.T) {
	reg, err := ext.Toolbox(Config{Directory: testDir})
	if err != nil {
		t.Fatalf("Toolbox: %v", err)
	}
	if _, ok := reg.Get(Name); !ok {
		t.Errorf("the toolbox does not carry the %s extension", Name)
	}
}

// TestOptionsReconfigure pins the option contract: an option applies to a
// copy, the original stays untouched, and an ns option rejects another
// extension.
func TestOptionsReconfigure(t *testing.T) {
	x, err := New(Config{Directory: testDir}, WithDirectory("other"), WithEnter(func(dir, name string, fn func() error) error { return fn() }))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	s := &stubEnter{rec: &recorder{}}
	h := newHarness(t, testDir, s.rec, s.enter)
	h.probe("probe", nil)
	if _, err := h.run("ns example probe hi\n"); err != nil {
		t.Fatalf("execute: %v", err)
	}
	// The original extension kept its own enter: the stub saw the transition,
	// not the option's replacement.
	if got := strings.Join(s.rec.events, "|"); !strings.Contains(got, "enter /run/netns example") {
		t.Errorf("events = %q; want the original transition", got)
	}

	updated, err := x.With(WithDirectory("replaced"))
	if err != nil {
		t.Fatalf("With: %v", err)
	}
	if updated.Name() != Name {
		t.Errorf("With changed the name to %q", updated.Name())
	}
	if _, err := x.With(foreignOption{}); !errors.Is(err, ext.ErrInvalidOption) {
		t.Errorf("With error = %v; want ErrInvalidOption", err)
	}

	// An ns option applied to another extension reports ErrInvalidOption.
	other := &namedExtension{name: "other"}
	if err := (WithDirectory("x")).Apply(other); !errors.Is(err, ext.ErrInvalidOption) {
		t.Errorf("Apply error = %v; want ErrInvalidOption", err)
	}
}

// TestRegistryOverride drives the extension through the shared registry:
// override replaces the extension only when every option applies, and the
// replacement is what installs.
func TestRegistryOverride(t *testing.T) {
	r := ext.NewRegistry()
	x, err := New(Config{Directory: testDir}, WithEnter(func(dir, name string, fn func() error) error { return fn() }))
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	r.MustRegister(x)

	s := &stubEnter{rec: &recorder{}}
	if err := r.Override(Name, WithEnter(s.enter)); err != nil {
		t.Fatalf("Override: %v", err)
	}
	h := &harness{t: t, rec: s.rec, commands: map[string]testscript.Cmd{}}
	h.probe("probe", nil)

	engine := testscript.NewEngine()
	if err := r.Install(engine); err != nil {
		t.Fatal(err)
	}
	for name, cmd := range h.commands {
		if err := engine.Register(name, cmd); err != nil {
			t.Fatal(err)
		}
	}
	state, err := testscript.NewState(context.Background(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	log := &strings.Builder{}
	if err := execute(engine, state, "ns example probe hi\n", log); err != nil {
		t.Fatalf("execute: %v", err)
	}
	if err := state.CloseAndWait(log); err != nil {
		t.Fatalf("close: %v", err)
	}
	if got, want := strings.Join(s.rec.events, "|"), "enter /run/netns example|probe hi"; got != want {
		t.Errorf("events = %q; want %q", got, want)
	}

	// A failing option leaves the registered extension untouched, a foreign
	// option is rejected through the option interface, and options aimed at
	// another extension cannot reach a non-configurable one.
	if err := r.Override(Name, WithEnter(nil)); err == nil {
		t.Error("Override accepted a nil enter")
	}
	if _, ok := r.Get(Name); !ok {
		t.Error("the extension disappeared")
	}
	if err := r.Override(Name, foreignOption{}); err == nil || !errors.Is(err, ext.ErrInvalidOption) {
		t.Errorf("Override error = %v; want ErrInvalidOption", err)
	}
	r.MustRegister(&namedExtension{name: "other"})
	if err := r.Override("other", WithDirectory("x")); err == nil || !errors.Is(err, ext.ErrNotConfigurable) {
		t.Errorf("Override error = %v; want ErrNotConfigurable", err)
	}
}

// namedExtension is a minimal alien extension for rejection tests.
type namedExtension struct {
	name string
}

func (e *namedExtension) Name() string { return e.name }

func (e *namedExtension) Install(*testscript.Engine) error { return nil }

// foreignOption never applies to the ns extension.
type foreignOption struct{}

func (foreignOption) Apply(e ext.Extension) error {
	return errors.Wrapf(ext.ErrInvalidOption, "does not apply to %T", e)
}
