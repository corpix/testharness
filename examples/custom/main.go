// Command custom is an example distribution: a consumer that builds on the
// standard testharness application and extends it with its own script command
// and CLI subcommand, without forking the application.
package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testscript"
)

// reverse returns the text with its runes in reverse order. It backs the
// reverse script command and the hello subcommand's assertions.
func reverse(text string) string {
	runes := []rune(text)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return string(runes)
}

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
		"reverse": reverseCommand(),
	}); err != nil {
		panic(err) // configuration: cannot fail before the first execution
	}
	if err := app.RegisterSubcommands(hello(app)); err != nil {
		panic(err)
	}
	return app
}

// reverseCommand is a custom script command, written against the aliased
// engine contracts.
func reverseCommand() testscript.Cmd {
	return testscript.Command(
		testscript.CmdUsage{
			Summary: "print the text reversed",
			Args:    "text...",
			Detail:  []string{"A consumer-provided command: it is a plain engine command."},
		},
		func(inv *testscript.Invocation) (testscript.Task, error) {
			out := reverse(strings.Join(inv.Args, " ")) + "\n"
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
			// The name travels through the environment only: the script never
			// contains it, so no name can change the program, whatever
			// characters it carries. The engine quotes environment values
			// inside regexp arguments, so the assertions stay literal.
			greeting := "hello, " + name
			script := &testharness.Archive{Comment: []byte(
				"echo $GREETING\nstdout ^$GREETING$\n" +
					"reverse $GREETING\nstdout ^$REVERSED$\n" +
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
				Environ: append(os.Environ(), "GREETING="+greeting, "REVERSED="+reverse(greeting)),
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
