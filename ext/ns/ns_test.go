// Unit tests of the ns command around a stubbed transition: forms, forwarding,
// classification and guard-failure handling run on every platform, while real
// namespace switching is exercised by the Linux integration tests.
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
	"git.tatikoma.dev/corpix/testscript"
)

// recorder collects what the stub observed, in call order.
type recorder struct {
	events []string
}

func (r *recorder) add(event string) { r.events = append(r.events, event) }

// harness runs scripts against an engine with the ns command under test and a
// set of probe commands.
type harness struct {
	t        *testing.T
	rec      *recorder
	commands map[string]testscript.Cmd
}

func newHarness(t *testing.T, dir func() string, rec *recorder, enter enterFunc) *harness {
	h := &harness{t: t, rec: rec, commands: map[string]testscript.Cmd{
		"ns": newCommand(dir, enter),
	}}
	return h
}

// probe records its arguments and, when named done, blocks until its context
// ends, so a background statement has something long-running to start.
func (h *harness) probe(name string, done chan struct{}) {
	h.commands[name] = testscript.Command(
		testscript.CmdUsage{Summary: "record the arguments", Args: "text...", Async: true},
		func(inv *testscript.Invocation) (testscript.Task, error) {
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
		})
}

func (h *harness) fail(name string, err error) {
	h.commands[name] = testscript.Command(
		testscript.CmdUsage{Summary: "fail"}, func(*testscript.Invocation) (testscript.Task, error) {
			return nil, err
		})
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

// stubEnter records the transition and runs the body, unless it was told to
// fail entering or restoring.
type stubEnter struct {
	rec      *recorder
	failFor  string       // namespace name that fails to enter
	failWith error        // the enter failure
	restore  string       // namespace name whose restoration fails
	body     func() error // the last body, for tests that run it themselves
	entered  bool         // whether a body ran
}

func (s *stubEnter) enter(dir, name string, fn func() error) error {
	s.rec.add("enter " + dir + " " + name)
	if name == s.failFor {
		return enterError{s.failWith}
	}
	s.body = fn
	if name == s.restore {
		s.entered = true
		if err := fn(); err != nil {
			return err
		}
		return restoreError{errors.New("stubbed restoration failure")}
	}
	s.entered = true
	return fn()
}

func TestCommandForms(t *testing.T) {
	ok := func(s *stubEnter) *harness { return newHarness(t, Dir(DefaultDir), s.rec, s.enter) }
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
	h := newHarness(t, Dir(DefaultDir), s.rec, s.enter)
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
	h := newHarness(t, Dir(DefaultDir), s.rec, s.enter)
	done := make(chan struct{})
	h.commands["cancel"] = testscript.Cancel()
	h.commands["wait"] = testscript.Wait()
	h.probe("probe", done)

	log, err := h.run("ns example probe &worker\ncancel worker\nwait worker\n")
	if err != nil {
		t.Fatalf("execute: %v (log %s)", err, log)
	}
	select {
	case <-done:
	default:
		t.Error("the background operation never completed")
	}
	if !strings.Contains(log, "[ns] background operation worker is initiated inside namespace \"example\"") {
		t.Errorf("log = %q; want the affinity note", log)
	}
}

// TestCommandNestedTransition pins that nested ns statements transition again:
// the inner body runs inside the inner namespace.
func TestCommandNestedTransition(t *testing.T) {
	s := &stubEnter{rec: &recorder{}}
	h := newHarness(t, Dir(DefaultDir), s.rec, s.enter)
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
		h := newHarness(t, Dir(DefaultDir), s.rec, s.enter)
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
		h := newHarness(t, Dir(DefaultDir), s.rec, s.enter)
		h.fail("nope", testscript.Assertion(errors.New("no match")))
		if _, err := h.run("! ns example nope\n"); err != nil {
			t.Errorf("execute: %v", err)
		}
	})

	t.Run("nested terminal failure is not negatable", func(t *testing.T) {
		s := &stubEnter{rec: &recorder{}}
		h := newHarness(t, Dir(DefaultDir), s.rec, s.enter)
		h.fail("boom", errors.New("terminal boom"))
		if _, err := h.run("! ns example boom\n"); err == nil || !strings.Contains(err.Error(), "terminal boom") {
			t.Errorf("error = %v; want the terminal failure reported", err)
		}
	})

	t.Run("enter failure is an operation failure", func(t *testing.T) {
		s := &stubEnter{rec: &recorder{}, failFor: "missing", failWith: errors.New("open: gone")}
		h := newHarness(t, Dir(DefaultDir), s.rec, s.enter)
		if _, err := h.run("! ns missing probe\n"); err != nil {
			t.Errorf("execute: %v", err)
		}
		_, err := h.run("ns missing probe\n")
		if !errors.Is(err, testscript.ErrOperation) || !strings.Contains(err.Error(), "gone") {
			t.Errorf("error = %v; want the enter failure as an operation failure", err)
		}
	})

	t.Run("restoration failure is terminal", func(t *testing.T) {
		s := &stubEnter{rec: &recorder{}, restore: "example"}
		h := newHarness(t, Dir(DefaultDir), s.rec, s.enter)
		h.probe("probe", nil)
		_, err := h.run("ns example probe\n")
		if err == nil || !strings.Contains(err.Error(), "failed to restore the original network namespace") {
			t.Fatalf("error = %v; want the restoration failure", err)
		}
		if errors.Is(err, testscript.ErrOperation) || errors.Is(err, testscript.ErrUsage) {
			t.Errorf("error = %v; want it unclassified", err)
		}
		if !s.entered {
			t.Error("the body did not run inside the transition")
		}
	})
}

// TestCommandStopPropagates pins that a control outcome inside the block ends
// the script cleanly: ns is a modifier, not a supervisor.
func TestCommandStopPropagates(t *testing.T) {
	s := &stubEnter{rec: &recorder{}}
	h := newHarness(t, Dir(DefaultDir), s.rec, s.enter)
	h.probe("probe", nil)

	log, err := h.run("ns example do\nstop\nprobe unreachable\nend\nprobe also unreachable\n")
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if strings.Contains(log, "unreachable") {
		t.Errorf("log = %q; want the stop to end the script", log)
	}
}

func TestCommands(t *testing.T) {
	commands := Commands(Dir(DefaultDir))
	if len(commands) != 1 || commands["ns"] == nil {
		t.Fatalf("Commands() = %v; want one ns command", commands)
	}
	if DefaultDir != "/run/netns" {
		t.Errorf("DefaultDir = %q; want the conventional directory", DefaultDir)
	}
}

func TestProbeIsolation(t *testing.T) {
	s := &stubEnter{rec: &recorder{}}
	h := newHarness(t, Dir(DefaultDir), s.rec, s.enter)
	h.probe("probe", nil)
	log, err := h.run("probe hello\n")
	if err != nil {
		t.Fatalf("direct: err=%v log=%q", err, log)
	}
	if got := strings.Join(s.rec.events, "|"); got != "probe hello" {
		t.Errorf("direct events = %q; want the probe recorded", got)
	}

	s2 := &stubEnter{rec: &recorder{}}
	h2 := newHarness(t, Dir(DefaultDir), s2.rec, s2.enter)
	h2.probe("probe", nil)
	log2, err2 := h2.run("ns example probe hello\n")
	if err2 != nil {
		t.Fatalf("nested: err=%v log=%q", err2, log2)
	}
	if got := strings.Join(s2.rec.events, "|"); got != "enter /run/netns example|probe hello" {
		t.Errorf("nested events = %q; want the transition and the probe", got)
	}
}
