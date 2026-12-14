package testharness

import (
	"git.tatikoma.dev/corpix/testharness/ext"
	"golang.org/x/tools/txtar"

	"git.tatikoma.dev/corpix/testscript"
)

// Script commands and the engine use the same types in either package.
// The extension contract and its registry are shared with ext packages.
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
	Matcher      = testscript.Matcher
	Predicate    = testscript.Predicate
	Archive      = txtar.Archive

	Extension    = ext.Extension
	Configurable = ext.Configurable
	Option       = ext.Option
	Registry     = ext.Registry
)
