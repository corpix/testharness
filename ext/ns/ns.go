// Package ns provides the ns script command: it runs commands and blocks
// inside existing, named Linux network namespaces. Namespaces are resolved
// below a directory in the way ip netns populates /run/netns; creating,
// deleting or provisioning namespaces is out of scope.
//
// Affinity: the nested invocation runs on the calling goroutine, whose thread
// is locked for the duration, so the nested command, foreground tasks, block
// bodies and scope cleanups all execute inside the namespace on one thread.
// The original namespace is restored when the nested invocation returns,
// fails, is canceled or panics. If restoration fails, the error is terminal
// and the thread stays locked inside the namespace until the goroutine exits;
// the harness tears the execution down away from that thread.
//
// Background: a background statement through ns binds its initiation. A
// subprocess started by exec inherits the namespace, so
//
//	ns example exec probe &srv
//	wait srv
//
// runs probe inside the namespace and collects its output, including the block
// form, where the operation outlives the block. Canceling such an operation
// interrupts the subprocess, and the wait reports how it ended. A command
// whose task runs in its own goroutine is not bound: it executes in the
// process's original namespace and must capture the namespace during Run and
// enter it itself. Goroutines started by nested commands have no affinity
// either. No goroutine ever observes a namespace it did not enter: the Go
// runtime creates threads from a clean template thread while the creating
// thread is locked.
package ns

import (
	"fmt"
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testscript"
)

// DefaultDir is the conventional directory of named network namespaces, the
// one ip netns populates.
const DefaultDir = "/run/netns"

// A restoreError reports that the calling thread's original namespace could
// not be restored. It is terminal: no expectation absorbs it, and execution
// must not continue on that thread.
type restoreError struct{ err error }

func (e restoreError) Error() string {
	return fmt.Sprintf("failed to restore the original network namespace: %v: the thread stays inside the foreign namespace and locked", e.err)
}

func (e restoreError) Unwrap() error { return e.err }

// An enterError reports that the namespace could not be resolved or entered.
type enterError struct{ err error }

func (e enterError) Error() string { return e.err.Error() }

func (e enterError) Unwrap() error { return e.err }

// The namespace transition: it runs fn inside the named namespace below dir on
// the calling goroutine and restores the original namespace afterwards, on
// every path. Guard failures are enterError and restoreError; fn's error is
// returned as it is.
type enterFunc func(dir, name string, fn func() error) error

// Dir returns a constant namespace directory source for Commands and Command.
func Dir(dir string) func() string {
	return func() string { return dir }
}

// Commands returns the ns script commands resolving named namespaces below the
// directory dir reports at each run.
func Commands(dir func() string) map[string]testscript.Cmd {
	return map[string]testscript.Cmd{"ns": Command(dir)}
}

// Command returns the ns script command: it resolves name below the directory
// dir reports, enters it on the calling goroutine, and invokes the nested
// command or block there.
func Command(dir func() string) testscript.Cmd {
	return newCommand(dir, enterNamed)
}

// newCommand builds the ns command around a transition, which is a seam for
// tests.
func newCommand(dir func() string, enter enterFunc) testscript.Cmd {
	return testscript.Command(
		testscript.CmdUsage{
			Summary: "run a command or a block inside a named network namespace",
			Args:    "name [command [args...]]",
			Block:   "<action...>",
			Detail: []string{
				"Resolves name below the namespace directory and enters it on the calling goroutine: the nested command, foreground tasks, block bodies and scope cleanups run inside the namespace on one operating thread.",
				"The original namespace is restored when the nested invocation returns, fails, is canceled, or panics.",
				"Background statements through ns bind their initiation: a subprocess started by exec inherits the namespace. A task that runs in its own goroutine does not, and must capture the namespace during Run and enter it itself.",
				"A block cannot run in the background.",
				"Only the network namespace changes: /etc/netns/name files are not mounted, unlike ip netns exec.",
			},
		},
		func(inv *testscript.Invocation) (testscript.Task, error) {
			return run(inv, dir(), enter)
		})
}

// run validates the invocation form and forwards the nested call through the
// namespace guard. Arguments are forwarded as written, unexpanded, so the
// nested command expands them itself.
func run(inv *testscript.Invocation, dir string, enter enterFunc) (testscript.Task, error) {
	raw, block := inv.Raw, inv.Block()
	switch {
	case len(raw) == 0:
		return nil, testscript.ErrUsage
	case block != nil:
		if inv.Background {
			return nil, testscript.Usage(errors.New("a block cannot run in the background"))
		}
		if len(raw) != 1 {
			return nil, testscript.ErrUsage
		}
	case len(raw) < 2:
		return nil, testscript.ErrUsage
	}
	name := inv.Args[0]
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/") {
		// The name resolves below dir: one path element, no separators, no
		// dot elements, no absolute paths.
		return nil, testscript.Usage(errors.Errorf("invalid namespace name %q", name))
	}

	var call testscript.Call
	if block != nil {
		call = testscript.Call{Block: block}
	} else {
		call = testscript.Call{
			Name: inv.Args[1],
			// The nested arguments stay as written: the invoked command
			// expands them itself.
			Args:          raw[2:],
			Background:    inv.Background,
			OperationName: inv.OperationName,
		}
	}
	if inv.Background {
		op := inv.OperationName
		if op == "" {
			op = "<anonymous>"
		}
		inv.State.Logf("[ns] background operation %s is initiated inside namespace %q: its task, if any, runs outside it\n", op, name)
	}

	if err := enter(dir, name, func() error {
		return inv.Invoke(call).Err
	}); err != nil {
		// A restoration failure is terminal and returned as it is. Entering
		// failed: the command ran and could not, which an expectation may
		// cover. Everything else is the nested outcome, already classified.
		var restore restoreError
		if errors.As(err, &restore) {
			return nil, err
		}
		var entere enterError
		if errors.As(err, &entere) {
			return nil, testscript.OperationFailed(entere.err)
		}
		// Everything else is the nested outcome, already classified and
		// framed with the nested statement's location.
		return nil, err
	}
	return nil, nil
}

// argText returns the unexpanded text of an argument, as written in the
// script.
func argText(arg testscript.Arg) string {
	var b strings.Builder
	for _, frag := range arg {
		b.WriteString(frag.Text)
	}
	return b.String()
}
