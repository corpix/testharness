package testharness

import (
	"git.tatikoma.dev/corpix/testscript"
	"github.com/urfave/cli/v3"
	"golang.org/x/tools/txtar"
)

// Script commands and the engine use the same types in either package.
type (
	Engine       = testscript.Engine
	Cmd          = testscript.Cmd
	Cond         = testscript.Cond
	CmdUsage     = testscript.CmdUsage
	CondUsage    = testscript.CondUsage
	Task         = testscript.Task
	Invocation   = testscript.Invocation
	Call         = testscript.Call
	Result       = testscript.Result
	Scope        = testscript.Scope
	State        = testscript.State
	Block        = testscript.Block
	Arg          = testscript.Arg
	Fragment     = testscript.Fragment
	Operation    = testscript.Operation
	CommandError = testscript.CommandError
	Execution    = testscript.Execution
	Archive      = txtar.Archive
)

type (
	Subcommand = cli.Command
	Flag       = cli.Flag
)
