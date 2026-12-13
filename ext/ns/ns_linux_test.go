//go:build linux

// Linux integration tests: real namespace switching through the ns command,
// against named namespaces the test provides itself. They run inside `just
// check` via the user-namespace re-exec in internal/test/namespace, and skip with an
// explicit reason where that is unavailable.
package ns

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/internal/test/namespace"

	"git.tatikoma.dev/corpix/testscript"
)

func TestMain(m *testing.M) {
	namespace.Main(m)
}

// namespaceID is the identity of the calling thread's network namespace, as in
// net:[4026532281].
func namespaceID(t testing.TB) string {
	t.Helper()
	id, err := os.Readlink("/proc/thread-self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// entryID resolves a named entry below dir to the namespace identity it
// publishes: the entry is a symlink to /proc/<pid>/ns/net, whose own link text
// is the identity.
func entryID(t testing.TB, dir, name string) string {
	t.Helper()
	target, err := os.Readlink(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	id, err := os.Readlink(target)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func goroutineID() string {
	var b [64]byte
	n := runtime.Stack(b[:], false)
	return strings.Fields(string(b[:n]))[1]
}

// integrationHarness runs scripts against the real ns extension with its
// default atlas/net transition and records what probe commands observed on
// the script goroutine.
type integrationHarness struct {
	h     *harness
	ids   []string // the network namespace of each probe invocation
	tids  []int    // the operating thread of each probe invocation
	goids []string // the goroutine of each probe invocation
}

func newIntegrationHarness(t *testing.T, dir string) *integrationHarness {
	t.Helper()
	x, err := New(Config{Directory: dir})
	if err != nil {
		t.Fatal(err)
	}
	ih := &integrationHarness{h: &harness{t: t, rec: &recorder{}, ns: x, commands: map[string]testscript.Cmd{}}}
	ih.h.commands["probe"] = testscript.Command(
		testscript.CmdUsage{
			Summary: "record the calling thread's namespace",
			Args:    "[note]",
		},
		testscript.Both(func(inv *testscript.Invocation) (testscript.Task, error) {
			return func(context.Context) (string, string, error) {
				id, _ := os.Readlink("/proc/thread-self/ns/net")
				ih.ids = append(ih.ids, id)
				ih.tids = append(ih.tids, syscall.Gettid())
				ih.goids = append(ih.goids, goroutineID())
				if len(inv.Args) == 0 {
					return "", "", nil
				}
				return inv.Args[0] + "\n", "", nil
			}, nil
		}),
	)
	return ih
}

func (ih *integrationHarness) run(program string) (string, error) {
	return ih.h.run(program)
}

// TestNSRunsInsideAndRestores pins the core contract: everything inside one
// ns statement runs in the named namespace on one dedicated thread, and the
// script goroutine never leaves its original namespace.
func TestNSRunsInsideAndRestores(t *testing.T) {
	namespace.Require(t)
	dir := namespace.Named(t, "example")
	target := entryID(t, dir, "example")
	before := namespaceID(t)

	ih := newIntegrationHarness(t, dir)
	log, err := ih.run("ns example do\nprobe inside-one\nprobe inside-two\nend\nprobe after\n")
	if err != nil {
		t.Fatalf("execute: %v (log %s)", err, log)
	}
	if len(ih.ids) != 3 {
		t.Fatalf("probes = %v; want three", ih.ids)
	}
	if ih.ids[0] != target || ih.ids[1] != target {
		t.Errorf("inside = %v, %v; want %v", ih.ids[0], ih.ids[1], target)
	}
	if ih.ids[2] != before {
		t.Errorf("after = %v; want the original %v", ih.ids[2], before)
	}
	// Affinity covers the nested invocation: both probes inside the block ran
	// on one goroutine and one locked thread, and the script goroutine ran the
	// third probe on its own, outside the namespace.
	if ih.goids[0] != ih.goids[1] {
		t.Errorf("goroutines = %v, %v; want one goroutine for the block", ih.goids[0], ih.goids[1])
	}
	if ih.goids[2] == ih.goids[0] {
		t.Error("the script goroutine entered the namespace")
	}
	if ih.tids[0] != ih.tids[1] {
		t.Errorf("tids = %d, %d; want one thread inside the block", ih.tids[0], ih.tids[1])
	}
	if namespaceID(t) != before {
		t.Errorf("script namespace = %v; want the original %v", namespaceID(t), before)
	}
}

// TestNSNested pins nested transitions: the inner body lands in the inner
// namespace, the outer body continues in the outer one, and the script leaves
// both.
func TestNSNested(t *testing.T) {
	namespace.Require(t)
	dir := namespace.Named(t, "outer")
	namespace.NamedIn(t, dir, "inner")
	outer, inner := entryID(t, dir, "outer"), entryID(t, dir, "inner")
	before := namespaceID(t)

	ih := newIntegrationHarness(t, dir)
	log, err := ih.run("ns outer do\nprobe in-outer\nns inner probe in-inner\nend\nprobe after\n")
	if err != nil {
		t.Fatalf("execute: %v (log %s)", err, log)
	}
	if len(ih.ids) != 3 {
		t.Fatalf("probes = %v; want three", ih.ids)
	}
	if ih.ids[0] != outer || ih.ids[1] != inner || ih.ids[2] != before {
		t.Errorf("ids = %v; want outer, inner, original", ih.ids)
	}
	if namespaceID(t) != before {
		t.Errorf("script namespace = %v; want the original %v", namespaceID(t), before)
	}
}

// TestNSExecInherits pins that a subprocess started through ns runs in the
// namespace, foreground and in the background, including the block form where
// the operation outlives the block.
func TestNSExecInherits(t *testing.T) {
	namespace.Require(t)
	dir := namespace.Named(t, "example")
	target := entryID(t, dir, "example")
	// The child terminates on its own, so wait collects a successful exit.
	child := "sh -c 'readlink /proc/self/ns/net; true'"
	program := "ns example exec " + child + "\nstdout '^%s$'\n"
	background := "ns example exec " + child + " &srv\nwait *srv\nstdout '^%s$'\n"
	blocked := "ns example do\nexec " + child + " &srv\nend\nwait *srv\nstdout '^%s$'\n"

	ih := newIntegrationHarness(t, dir)
	ih.h.commands["wait"] = testscript.Wait()
	ih.h.commands["cancel"] = testscript.Cancel()

	for _, tc := range []struct {
		name   string
		script string
	}{
		{"foreground", fmt.Sprintf(program, regexp.QuoteMeta(target))},
		{"background", fmt.Sprintf(background, regexp.QuoteMeta(target))},
		{"block with background", fmt.Sprintf(blocked, regexp.QuoteMeta(target))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log, err := ih.run(tc.script)
			if err != nil {
				t.Fatalf("execute: %v (log %s)", err, log)
			}
		})
	}
}

// TestNSBackgroundBlockStatementRejected pins that a block cannot run in the
// background: block execution is synchronous under its supervising handler.
func TestNSBackgroundBlockStatementRejected(t *testing.T) {
	namespace.Require(t)
	dir := namespace.Named(t, "example")

	ih := newIntegrationHarness(t, dir)
	_, err := ih.run("ns example &worker do\nend\n")
	if !errors.Is(err, testscript.ErrUsage) {
		t.Errorf("error = %v; want a usage error", err)
	}
}

// TestNSFailureRestores covers the failure matrix: an operation failure, an
// assertion failure, a terminal error and a panic all leave the script
// goroutine in its original namespace with the outcome preserved.
func TestNSFailureRestores(t *testing.T) {
	namespace.Require(t)
	dir := namespace.Named(t, "example")
	before := namespaceID(t)

	newH := func(t *testing.T) *integrationHarness {
		ih := newIntegrationHarness(t, dir)
		ih.h.fail("opboom", testscript.OperationFailed(errors.New("op boom")))
		ih.h.fail("assertboom", testscript.Assertion(errors.New("assert boom")))
		ih.h.fail("terminalboom", errors.New("terminal boom"))
		ih.h.commands["panics"] = testscript.Command(
			testscript.CmdUsage{
				Summary: "panic in the foreground",
			},
			testscript.Handlers{Foreground: func(*testscript.Invocation) (testscript.Task, error) { panic("ns boom") }},
		)
		return ih
	}

	t.Run("operation failure", func(t *testing.T) {
		ih := newH(t)
		log, err := ih.run("! ns example opboom\nprobe after\n")
		if err != nil {
			t.Fatalf("execute: %v (log %s)", err, log)
		}
		if ih.ids[len(ih.ids)-1] != before {
			t.Errorf("namespace after = %v; want the original", ih.ids[len(ih.ids)-1])
		}
	})

	t.Run("assertion failure", func(t *testing.T) {
		ih := newH(t)
		if _, err := ih.run("! ns example assertboom\n"); err != nil {
			t.Fatalf("execute: %v", err)
		}
		if namespaceID(t) != before {
			t.Errorf("namespace = %v; want the original", namespaceID(t))
		}
	})

	t.Run("terminal failure", func(t *testing.T) {
		ih := newH(t)
		_, err := ih.run("ns example terminalboom\n")
		if err == nil || !strings.Contains(err.Error(), "terminal boom") {
			t.Fatalf("error = %v; want the terminal failure", err)
		}
		if namespaceID(t) != before {
			t.Errorf("namespace = %v; want the original", namespaceID(t))
		}
	})

	t.Run("panic", func(t *testing.T) {
		ih := newH(t)
		_, err := ih.run("ns example do\npanics\nend\n")
		if err == nil || !strings.Contains(err.Error(), "ns boom") {
			t.Fatalf("error = %v; want the panic reported", err)
		}
		if namespaceID(t) != before {
			t.Errorf("namespace = %v; want the original after the panic", namespaceID(t))
		}
	})
}

// TestNSComposesWithEngineCapabilities validates the modifier against the
// engine's composition primitives: derived contexts, explicit scopes and
// output capture.
func TestNSComposesWithEngineCapabilities(t *testing.T) {
	namespace.Require(t)
	dir := namespace.Named(t, "example")

	newH := func(t *testing.T) *integrationHarness {
		ih := newIntegrationHarness(t, dir)
		// bounded: run the block under a deadline, the engine composition
		// example, so a derived context reaches the nested invocation.
		ih.h.commands["bounded"] = testscript.Command(
			testscript.CmdUsage{
				Summary: "run the block under a deadline",
				Args:    "duration",
				Block:   "<action...>",
			},
			testscript.Handlers{Foreground: func(inv *testscript.Invocation) (testscript.Task, error) {
				d, err := time.ParseDuration(inv.Args[0])
				if err != nil {
					return nil, err
				}
				return nil, inv.Invoke(testscript.Call{
					Block: inv.Block(),
					Derive: func(p context.Context) (context.Context, context.CancelFunc) {
						return context.WithTimeout(p, d)
					},
				}).Err
			}},
		)
		// hang: blocks until its context ends.
		ih.h.commands["hang"] = testscript.Command(
			testscript.CmdUsage{
				Summary: "block until canceled",
			},
			testscript.Both(func(inv *testscript.Invocation) (testscript.Task, error) {
				return func(ctx context.Context) (string, string, error) {
					<-ctx.Done()
					return "", "", ctx.Err()
				}, nil
			}),
		)
		// with: opens a scope with a bound command, the engine composition
		// example.
		ih.h.commands["with"] = testscript.Command(
			testscript.CmdUsage{
				Summary: "run the block with a scoped binding",
				Args:    "name",
				Block:   "<action...>",
			},
			testscript.Handlers{Foreground: func(inv *testscript.Invocation) (testscript.Task, error) {
				return nil, inv.InScope(func(s *testscript.Scope) error {
					if err := s.Bind("use", testscript.Command(
						testscript.CmdUsage{
							Summary: "use the scoped binding",
							Args:    "what",
						},
						testscript.Handlers{Foreground: func(inv *testscript.Invocation) (testscript.Task, error) {
							return nil, nil
						}},
					)); err != nil {
						return err
					}
					return inv.Invoke(testscript.Call{Scope: s, Block: inv.Block()}).Err
				})
			}},
		)
		return ih
	}

	// A derived deadline cancels a hanging nested command, and the guard
	// restores the namespace on the way out.
	t.Run("derived context", func(t *testing.T) {
		ih := newH(t)
		before := namespaceID(t)
		_, err := ih.run("bounded 50ms do\nns example hang\nend\n")
		if err == nil || !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("error = %v; want the derived deadline", err)
		}
		if namespaceID(t) != before {
			t.Errorf("namespace = %v; want the original", namespaceID(t))
		}
	})

	// Scope-bound commands resolve inside ns.
	t.Run("explicit scope", func(t *testing.T) {
		ih := newH(t)
		log, err := ih.run("with res do\nns example do\nuse res\nend\nend\n")
		if err != nil {
			t.Fatalf("execute: %v (log %s)", err, log)
		}
	})

	// Output capture sees the nested command's output.
	t.Run("output capture", func(t *testing.T) {
		ih := newH(t)
		ih.h.commands["capture"] = testscript.Command(
			testscript.CmdUsage{
				Summary: "capture the block's output",
				Block:   "<action...>",
			},
			testscript.Handlers{Foreground: func(inv *testscript.Invocation) (testscript.Task, error) {
				res := inv.Invoke(testscript.Call{Block: inv.Block(), CaptureOutput: true})
				if res.Err != nil {
					return nil, res.Err
				}
				ih.h.rec.add("captured:" + strings.TrimSpace(res.Stdout))
				return nil, nil
			}},
		)
		log, err := ih.run("capture do\nns example probe emitted\nend\n")
		if err != nil {
			t.Fatalf("execute: %v (log %s)", err, log)
		}
		if got := strings.Join(ih.h.rec.events, "|"); !strings.Contains(got, "captured:emitted") {
			t.Errorf("events = %q; want the captured nested output", got)
		}
	})
}

// TestNSThreadPoolStaysClean characterizes the runtime contract the guard
// relies on: while the namespace-bound thread is locked, the Go runtime
// creates its threads from a clean template thread, so no goroutine ever
// observes the foreign namespace.
func TestNSThreadPoolStaysClean(t *testing.T) {
	namespace.Require(t)
	dir := namespace.Named(t, "example")
	before := namespaceID(t)

	ih := newIntegrationHarness(t, dir)
	// The window churns the scheduler: blocking subprocesses started from
	// inside the namespace, collected when they terminate on their own.
	log, err := ih.run(`ns example do
exec sh -c 'sleep 0.05; true' &one
exec sh -c 'sleep 0.05; true' &two
end
wait
`)
	if err != nil {
		t.Fatalf("execute: %v (log %s)", err, log)
	}

	entries, err := os.ReadDir("/proc/self/task")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		id, err := os.Readlink("/proc/self/task/" + e.Name() + "/ns/net")
		if err != nil {
			continue
		}
		if id != before {
			t.Errorf("thread %s is in %v; want the original %v", e.Name(), id, before)
		}
	}
}
