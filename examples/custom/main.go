// Command custom builds a distribution on the standard CLI.
package main

import (
	"context"
	"io"
	"os"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/examples/custom/reverse"
)

type distributionConfig struct {
	testharness.Config `yaml:",inline"`
	Reverse            reverse.Config `yaml:"reverse"`
}

func main() { newCLI(nil, nil).Main() }

func newCLI(stdout, stderr io.Writer) *testharness.CLI {
	return testharness.NewCLI(testharness.CLIOptions[distributionConfig]{
		Stdout:   stdout,
		Stderr:   stderr,
		Validate: func(cfg *distributionConfig) error { return cfg.Reverse.Validate() },
		Configure: func(app *testharness.App, cfg *distributionConfig) error {
			return app.Engine().Register("reverse", reverse.Command(cfg.Reverse))
		},
		Subcommands: []func() *testharness.Subcommand{hello},
	})
}

func hello() *testharness.Subcommand {
	return &testharness.Subcommand{
		Name:      "hello",
		Usage:     "greet through the reverse command",
		ArgsUsage: "NAME",
		Action: func(ctx context.Context, cmd *testharness.Subcommand) error {
			args := cmd.Args()
			if args.Len() != 1 {
				return testharness.Exit(errors.New("hello takes exactly one name"), testharness.StatusUsage)
			}
			// The name travels through the environment only, so it cannot
			// inject statements. The engine quotes it in regexp arguments.
			greeting := "hello, " + args.First()
			script := &testharness.Archive{Comment: []byte(
				"echo $GREETING\nstdout ^$GREETING$\n" +
					"reverse $GREETING\nstdout ^$REVERSED.*$\n" +
					"reverse 'dlrow olleh'\nstdout '^hello world.*$'\n",
			)}
			workdir, err := os.MkdirTemp("", "custom-hello-")
			if err != nil {
				return err
			}
			defer func() { _ = os.RemoveAll(workdir) }()
			app, _ := testharness.AppFromContext(ctx)
			_, runErr := app.RunScript(ctx, &testharness.Run{
				Name: "hello.txtar", Script: script, Workdir: workdir,
				Environ: append(os.Environ(), "GREETING="+greeting, "REVERSED="+reverse.Text(greeting)),
				Log:     cmd.Root().Writer,
			})
			return runErr
		},
	}
}
