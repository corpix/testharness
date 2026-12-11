// Package testharness runs testscript programs against infrastructure: it is a
// CLI application and a library on top of the testscript execution engine.
//
// The script language, the dispatcher, scopes, background operations and error
// classification belong to the engine; this package adds the host around it.
// New returns an application with the standard toolbox registered, Register*
// add script commands, conditions and CLI subcommands, RunScript executes a
// script without a process around it, and Main is the standard executable
// entry point. The standard CLI is itself built on that surface, and custom
// distributions are built the same way.
package testharness

import (
	"context"
	"fmt"
	"io"
	"os"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testscript"
	"github.com/urfave/cli/v3"

	"git.tatikoma.dev/corpix/testharness/ext/ns"
)

// The script engine and its extension contracts, aliased so that the
// application's signatures and the engine's types are interchangeable:
// extensions are written against either package.
type (
	Engine = testscript.Engine
	Cmd    = testscript.Cmd
	Cond   = testscript.Cond

	CmdUsage  = testscript.CmdUsage
	CondUsage = testscript.CondUsage
	Task      = testscript.Task

	Invocation = testscript.Invocation
	Call       = testscript.Call
	Result     = testscript.Result
	Scope      = testscript.Scope
	State      = testscript.State
	Block      = testscript.Block
	Arg        = testscript.Arg
	Fragment   = testscript.Fragment
	Operation  = testscript.Operation

	CommandError = testscript.CommandError
)

// The CLI contracts subcommands are written against.
type (
	Subcommand = cli.Command
	Flag       = cli.Flag
)

// A StatusError carries a process exit status: Main exits with it. Subcommands
// return one to select a status other than the failure default.
type StatusError struct {
	Status int
	Err    error
}

func (e *StatusError) Error() string {
	if e.Err == nil {
		return fmt.Sprintf("exit status %d", e.Status)
	}
	return e.Err.Error()
}

func (e *StatusError) Unwrap() error { return e.Err }

// Exit wraps err with a process exit status for Main to report.
func Exit(err error, status int) error {
	return &StatusError{Err: err, Status: status}
}

// An extension is one entry of the standard toolbox: a registration function
// that installs the extension's script commands and conditions.
type extension struct {
	name     string
	register func(*App) error
}

// standardExtensions are the extensions of the standard distribution, in
// registration order. Domain-specific extensions stay out of this table; a
// custom distribution registers its own with RegisterCommands and
// RegisterSubcommands.
var standardExtensions = []extension{
	{name: "ns", register: registerNS},
}

// registerNS installs the ns script commands, resolving named namespaces in
// the directory NetNSDir holds at each run.
func registerNS(a *App) error {
	for name, cmd := range ns.Commands(func() string { return a.NetNSDir }) {
		if err := a.RegisterCommands(map[string]Cmd{name: cmd}); err != nil {
			return err
		}
	}
	return nil
}

// registerStandard walks the standard toolbox in one pass. Registration is
// configuration: it cannot fail before the first execution, which is why New
// discards the error.
func (a *App) registerStandard() error {
	for _, ext := range standardExtensions {
		if err := ext.register(a); err != nil {
			return errors.Errorf("register %s: %w", ext.name, err)
		}
	}
	return nil
}

// An App is a testharness application: a script engine with the standard
// toolbox and the subcommands that expose it.
type App struct {
	// Cli is the urfave/cli command the application dispatches through.
	// Flags, help text and subcommand wiring are configured on it directly.
	Cli *Subcommand

	// Stdout receives command output and Stderr receives diagnostics. They
	// default to the process's streams.
	Stdout io.Writer
	Stderr io.Writer

	// NetNSDir is the directory the standard ns extension resolves named
	// network namespaces in. It defaults to ns.DefaultDir and is read at
	// each run, so scripts can be reconfigured between executions.
	NetNSDir string

	engine *Engine
}

// New returns an application with the standard toolbox registered: the engine
// defaults plus the standard extensions. Consumers extend it with
// RegisterCommands, RegisterConds and RegisterSubcommands before the first
// execution.
func New() *App {
	a := &App{
		NetNSDir: ns.DefaultDir,
		Stdout:   os.Stdout,
		Stderr:   os.Stderr,
		engine:   testscript.NewEngine(),
	}
	a.Cli = &Subcommand{
		Usage:        "run testscript programs extended for infrastructure testing",
		Commands:     []*Subcommand{a.runCommand()},
		Action:       a.rootAction,
		OnUsageError: onUsageError,
	}
	a.Cli.Writer = a.Stdout
	a.Cli.ErrWriter = a.Stderr
	// urfave exits the process when an action returns an ExitCoder. The
	// handler keeps Run library-safe: Main owns diagnostics and the exit
	// status.
	a.Cli.ExitErrHandler = func(context.Context, *Subcommand, error) {}

	_ = a.registerStandard()
	return a
}

// RegisterCommands makes cmds available to scripts, replacing any command
// registered under the same name. Registration is configuration: it fails once
// the engine has started executing a script.
func (a *App) RegisterCommands(cmds map[string]Cmd) error {
	for name, cmd := range cmds {
		if err := a.engine.Register(name, cmd); err != nil {
			return err
		}
	}
	return nil
}

// RegisterConds makes conds available as script conditions, replacing any
// condition registered under the same name. Like RegisterCommands, it is
// configuration and fails once scripts execute.
func (a *App) RegisterConds(conds map[string]Cond) error {
	for name, cond := range conds {
		if err := a.engine.RegisterCond(name, cond); err != nil {
			return err
		}
	}
	return nil
}

// RegisterSubcommands adds CLI subcommands, in registration order, after the
// standard ones. A name or alias that is already taken is an error.
func (a *App) RegisterSubcommands(subcommands ...*Subcommand) error {
	for _, subcommand := range subcommands {
		if subcommand == nil {
			return errors.New("RegisterSubcommands: nil subcommand")
		}
		if subcommand.Name == "" {
			return errors.New("RegisterSubcommands: unnamed subcommand")
		}
		if err := a.checkSubcommandName(subcommand); err != nil {
			return err
		}
		a.Cli.Commands = append(a.Cli.Commands, subcommand)
	}
	return nil
}

// checkSubcommandName reports whether name or one of the subcommand's aliases
// is already taken.
func (a *App) checkSubcommandName(subcommand *Subcommand) error {
	names := append([]string{subcommand.Name}, subcommand.Aliases...)
	for _, sub := range a.Cli.Commands {
		taken := append([]string{sub.Name}, sub.Aliases...)
		for _, name := range names {
			for _, other := range taken {
				if name == other {
					return errors.Errorf("subcommand %q is already registered", name)
				}
			}
		}
	}
	return nil
}

// Engine returns the underlying script engine, for consumers that drive it
// directly: Register, ListCmds, or Execute on a State they built themselves.
func (a *App) Engine() *Engine {
	return a.engine
}
