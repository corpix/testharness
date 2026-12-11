// Package ns provides the ns script command: it runs commands and blocks
// inside existing, named Linux network namespaces. Namespaces are resolved
// below a directory in the way ip netns populates /run/netns; creating,
// deleting or provisioning namespaces is out of scope.
//
// The ns extension is a testharness extension ([Extension]): it installs the
// command on an engine, and its directory and transition are options
// ([WithDirectory], [WithEnter]) that also work through the extension
// registry's Override. The transition goes through git.tatikoma.dev/corpix/
// atlas/net: the body runs on a dedicated goroutine whose operating thread is
// locked for the duration, so the nested command, foreground tasks, block
// bodies and scope cleanups all execute inside the namespace on one thread.
// The original namespace is restored when the body returns, fails, is
// canceled or panics. If restoration fails, the thread stays locked in the
// foreign namespace — the Go runtime retires it and never runs another
// goroutine on it — and the transition reports the failure; no goroutine ever
// observes a namespace it did not enter, because the runtime creates threads
// from a clean template thread while the creating thread is locked.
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
// either.
package ns

import (
	stderrors "errors"
	"path/filepath"
	"runtime"
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext"
	"git.tatikoma.dev/corpix/testscript"
)

// Name is the extension's name: the script command it installs.
const Name = "ns"

// An EnterFunc is the namespace transition: it runs fn inside the named
// namespace below dir and restores the original namespace afterwards, on
// every path. The default transition enters through atlas/net; tests and
// distributions may replace it with [WithEnter].
type EnterFunc func(dir, name string, fn func() error) error

// An Option reconfigures an [Extension] at construction or through the
// extension registry.
type Option func(*Extension) error

// Apply reconfigures e. An option written for the ns extension reports
// [ext.ErrInvalidOption] when applied to another extension.
func (o Option) Apply(e ext.Extension) error {
	target, ok := e.(*Extension)
	if !ok {
		return errors.Wrapf(ext.ErrInvalidOption, "ns option does not apply to %T", e)
	}
	return o(target)
}

// WithDirectory replaces the namespace directory the command resolves names
// below. The directory is validated and resolved when the extension is
// finalized.
func WithDirectory(dir string) Option {
	return func(e *Extension) error {
		e.cfg.Directory = dir
		return nil
	}
}

// WithEnter replaces the namespace transition. A nil fn is rejected.
func WithEnter(fn EnterFunc) Option {
	return func(e *Extension) error {
		if fn == nil {
			return errors.New("ns: enter must not be nil")
		}
		e.enter = fn
		return nil
	}
}

// An Extension provides the ns script command with its configuration: a
// namespace directory and the transition into a namespace. An Extension is
// immutable once finalized; reconfiguration produces a new extension.
type Extension struct {
	cfg   Config
	dir   string
	enter EnterFunc
}

// New validates cfg and returns the ns extension with the default
// transition. Options are applied in order and the result is finalized: a
// valid configuration and a resolved directory.
func New(cfg Config, opts ...Option) (*Extension, error) {
	e := &Extension{cfg: cfg, enter: defaultEnter}
	for _, opt := range opts {
		if err := opt(e); err != nil {
			return nil, err
		}
	}
	if err := e.finalize(); err != nil {
		return nil, err
	}
	return e, nil
}

// With applies opts to a copy of the extension and returns the result. The
// original extension is untouched, so the registry can replace it only when
// every option applies.
func (e *Extension) With(opts ...ext.Option) (ext.Extension, error) {
	clone := *e
	for _, opt := range opts {
		if err := opt.Apply(&clone); err != nil {
			return nil, err
		}
	}
	if err := clone.finalize(); err != nil {
		return nil, err
	}
	return &clone, nil
}

// finalize validates the configuration and resolves the directory from the
// invocation-time working directory.
func (e *Extension) finalize() error {
	if err := e.cfg.Validate(); err != nil {
		return err
	}
	abs, err := filepath.Abs(e.cfg.Directory)
	if err != nil {
		return errors.Errorf("ns.directory: %w", err)
	}
	e.dir = abs
	return nil
}

// Name returns the extension's name: the script command it installs.
func (e *Extension) Name() string { return Name }

// Install registers the ns command on the engine.
func (e *Extension) Install(engine *testscript.Engine) error {
	return engine.Register(Name, e.command())
}

// command returns the ns script command: it resolves the name below the
// extension's directory, enters it, and invokes the nested command or block
// there.
func (e *Extension) command() testscript.Cmd {
	return testscript.Command(
		testscript.CmdUsage{
			Summary:   "run a command or a block inside a named network namespace",
			Args:      "name [command [args...]]",
			Block:     "<action...>",
			Delegates: true,
			Detail: []string{
				"Resolves name below the namespace directory and enters it on a dedicated goroutine whose thread is locked for the whole nested invocation: the nested command, foreground tasks, block bodies and scope cleanups run inside the namespace on one operating thread.",
				"The original namespace is restored when the nested invocation returns, fails, is canceled, or panics. If restoration fails, the thread stays locked in the foreign namespace and is retired by the runtime; the transition reports the failure.",
				"Background statements through ns bind their initiation: a subprocess started by exec inherits the namespace. A task that runs in its own goroutine does not, and must capture the namespace during Run and enter it itself.",
				"A block cannot run in the background.",
				"Only the network namespace changes: /etc/netns/name files are not mounted, unlike ip netns exec.",
			},
		},
		func(inv *testscript.Invocation) (testscript.Task, error) {
			return e.run(inv)
		})
}

// run validates the invocation form and forwards the nested call through the
// namespace transition. Arguments are forwarded as written, unexpanded, so
// the nested command expands them itself.
//
// The outcome follows the body's fate inside the transition: an entry
// failure — the body never ran — is an operation failure an expectation may
// cover; the body's own outcome propagates unchanged; a body that left
// through runtime.Goexit leaves the script the same way; a body that panicked
// panics again after the namespace was restored; and a failed restoration
// fails the script terminally, preserving the body's outcome alongside it.
func (e *Extension) run(inv *testscript.Invocation) (testscript.Task, error) {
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

	// The transition runs the body off the calling goroutine, so the body's
	// fate is observed through these flags: a panic is recovered here so the
	// namespace is restored first and raised again below, and a Goexit skips
	// the done flag for the caller to reproduce.
	var (
		bodyRan  bool
		bodyDone bool
		bodyErr  error
		panicked bool
		panicVal any
	)
	err := e.enter(e.dir, name, func() error {
		bodyRan = true
		defer func() {
			if r := recover(); r != nil {
				panicked, panicVal = true, r
			}
		}()
		bodyErr = inv.Invoke(call).Err
		bodyDone = true
		return nil
	})

	switch {
	case panicked:
		panic(panicVal)
	case !bodyRan:
		if err == nil {
			return nil, errors.New("ns: the transition returned without entering or running the body")
		}
		// Entering failed: the command ran and could not, which an
		// expectation may cover.
		return nil, testscript.OperationFailed(err)
	case !bodyDone:
		// The body left through runtime.Goexit: its deferred cleanups ran
		// inside the transition, and the script ends the same way.
		runtime.Goexit()
	}
	if err != nil {
		// Restoration failed after the body ran: the outcome is terminal,
		// and the body's own outcome is preserved alongside the failure.
		return nil, stderrors.Join(bodyErr, err)
	}
	return nil, bodyErr
}
