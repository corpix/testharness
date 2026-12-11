// Command custom is an example distribution: a consumer that builds on the
// standard testharness application and extends it with its own script command
// and CLI subcommand, without forking the application.
package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testscript"
)

func main() {
	// Main installs signals, prints diagnostics and maps the exit status: a
	// custom distribution is a thin main over the public application.
	newApp().Main()
}

// newApp constructs the distribution: the standard toolbox, a custom script
// command, and a custom CLI subcommand that drives scripts programmatically.
func newApp() *testharness.App {
	app := testharness.New()
	if err := app.RegisterCommands(map[string]testharness.Cmd{
		"reverse": reverse(),
	}); err != nil {
		panic(err) // configuration: cannot fail before the first execution
	}
	if err := app.RegisterSubcommands(hello(app)); err != nil {
		panic(err)
	}
	return app
}

// reverse is a custom script command, written against the aliased engine
// contracts.
func reverse() testscript.Cmd {
	return testscript.Command(
		testscript.CmdUsage{
			Summary: "print the text reversed",
			Args:    "text...",
			Detail:  []string{"A consumer-provided command: it is a plain engine command."},
		},
		func(inv *testscript.Invocation) (testscript.Task, error) {
			text := []rune(strings.Join(inv.Args, " "))
			for i, j := 0, len(text)-1; i < j; i, j = i+1, j-1 {
				text[i], text[j] = text[j], text[i]
			}
			out := string(text) + "\n"
			return func(context.Context) (string, string, error) { return out, "", nil }, nil
		})
}

// hello is a custom CLI subcommand: it executes a script through the
// application, the way the standard run subcommand does.
func hello(app *testharness.App) *testharness.Subcommand {
	return &testharness.Subcommand{
		Name:      "hello",
		Usage:     "greet through the reverse command",
		ArgsUsage: "name",
		Action: func(ctx context.Context, cmd *testharness.Subcommand) error {
			args := cmd.Args()
			if args.Len() != 1 {
				return testharness.Exit(errors.New("hello takes exactly one name"), testharness.StatusUsage)
			}
			name := args.Get(0)
			greeting := []rune("hello, " + name)
			for i, j := 0, len(greeting)-1; i < j; i, j = i+1, j-1 {
				greeting[i], greeting[j] = greeting[j], greeting[i]
			}
			// The greeting travels through the environment, so a name with
			// script metacharacters cannot change the program.
			script := &testharness.Archive{Comment: []byte(
				"echo $GREETING\nstdout '^" + regexp.QuoteMeta(string(greeting)) + "$'\n" +
					"reverse 'dlrow olleh'\nstdout '^hello world$'\n",
			)}
			workdir, err := os.MkdirTemp("", "custom-hello-")
			if err != nil {
				return err
			}
			defer os.RemoveAll(workdir)

			stdout := &bytes.Buffer{}
			if err := app.RunScript(ctx, &testharness.Run{
				Name:    "hello.txtar",
				Script:  script,
				Workdir: workdir,
				Environ: append(os.Environ(), "GREETING="+string(greeting)),
				Log:     stdout,
			}); err != nil {
				return err
			}
			// The transcript goes to the application's stdout, so embedding
			// consumers can redirect it.
			fmt.Fprint(app.Stdout, stdout.String())
			return nil
		},
	}
}
