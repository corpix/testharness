// Package testharness defines commands for scripts that exercise a system.
package testharness

import (
	"context"

	"git.tatikoma.dev/corpix/testscript"
	"git.tatikoma.dev/corpix/testscript/scripttest"
)

// NewEngine returns a test engine with this harness's commands registered.
func NewEngine() (*testscript.Engine, error) {
	engine := scripttest.NewEngine()
	err := engine.Register("hello", testscript.Command(
		testscript.CmdUsage{Summary: "greet a name", Args: "name"},
		func(inv *testscript.Invocation) (testscript.Task, error) {
			if len(inv.Args) != 1 {
				return nil, testscript.ErrUsage
			}
			name := inv.Args[0]
			return func(context.Context) (string, string, error) {
				return "hello, " + name + "\n", "", nil
			}, nil
		}))
	if err != nil {
		return nil, err
	}
	return engine, nil
}
