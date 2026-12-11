package testharness

import (
	"context"
	stderrors "errors"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"git.tatikoma.dev/corpix/atlas/errors"
	"github.com/urfave/cli/v3"
	"golang.org/x/tools/txtar"

	"git.tatikoma.dev/corpix/testharness/ext/ns"
)

// Exit statuses of the standard application.
const (
	// StatusPass reports a script that passed, including one that ended in a
	// clean stop.
	StatusPass = 0
	// StatusFailure reports a script that failed, a panicking command, or a
	// failed teardown.
	StatusFailure = 1
	// StatusUsage reports an invocation error: nothing executed.
	StatusUsage = 2
)

// Run dispatches args through the application's CLI. It is the library-level
// entry point: unlike Main it installs no signal handling and does not exit the
// process. args are the arguments after the program name, as in os.Args[1:].
// Help, usage and diagnostic writers follow Stdout and Stderr at call time.
func (a *App) Run(ctx context.Context, args []string) error {
	name := a.Cli.Name
	if name == "" {
		name = filepath.Base(os.Args[0])
	}
	a.Cli.Writer = a.Stdout
	a.Cli.ErrWriter = a.Stderr
	return a.Cli.Run(ctx, append([]string{name}, args...))
}

// Main runs the application as a process: it installs SIGINT and SIGTERM
// handling, dispatches os.Args through the CLI, writes diagnostics to Stderr
// and exits with the mapped status. Main never returns.
//
// The first signal cancels the run and restores default handling, so a second
// signal kills the process even when teardown is stuck. The exit status is
// StatusPass on success, StatusUsage when the invocation is wrong and nothing
// executed, 128 plus the signal number when a signal interrupted the run, and
// StatusFailure for everything else.
func (a *App) Main() {
	os.Exit(a.main(os.Args[1:]))
}

// main is Main without the exit, for tests.
func (a *App) main(args []string) (status int) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()

	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigs)

	interrupted := make(chan os.Signal, 1)
	go func() {
		select {
		case sig := <-sigs:
			interrupted <- sig
			// Restore default handling: a second signal kills the process even
			// when teardown is stuck.
			signal.Stop(sigs)
			stop()
		case <-ctx.Done():
		}
	}()

	err := a.Run(ctx, args)

	var sig os.Signal
	select {
	case sig = <-interrupted:
	default:
	}
	if err != nil {
		fmt.Fprintf(a.Stderr, "%s: %v\n", a.name(), err)
	}
	return a.status(err, sig)
}

// name is the program name diagnostics carry. urfave fills Cli.Name during
// Run; before that, the executable's base name is used.
func (a *App) name() string {
	if a.Cli.Name != "" {
		return a.Cli.Name
	}
	return filepath.Base(os.Args[0])
}

// status maps a Run outcome to a process exit status: nil passes, a StatusError
// carries its own status, an interrupted run exits 128 plus the signal number
// whatever its outcome, and every other failure exits 1. A script failure
// keeps StatusFailure even when its cause is a subprocess exit: the child's
// status is the script's business, not the process's. A consumer subcommand's
// urfave exit error maps to its status.
func (a *App) status(err error, sig os.Signal) int {
	if err == nil {
		return StatusPass
	}
	if sig != nil {
		if s, ok := sig.(syscall.Signal); ok {
			return 128 + int(s)
		}
	}
	var coded *StatusError
	if errors.As(err, &coded) {
		return coded.Status
	}
	var scripted *CommandError
	if errors.As(err, &scripted) {
		return StatusFailure
	}
	var coder cli.ExitCoder
	if errors.As(err, &coder) {
		return coder.ExitCode()
	}
	return StatusFailure
}

// rootAction runs when no subcommand matched: a bare invocation and an unknown
// command are both invocation errors.
func (a *App) rootAction(ctx context.Context, cmd *Subcommand) error {
	if args := cmd.Args(); args.Present() {
		return Exit(errors.Errorf("unknown command %q", args.First()), StatusUsage)
	}
	return Exit(errors.New("no command given"), StatusUsage)
}

// onUsageError reports flag mistakes with urfave's default wording and the
// invocation-error status.
func onUsageError(ctx context.Context, cmd *Subcommand, err error, subcommand bool) error {
	fmt.Fprintf(cmd.Root().ErrWriter, "Incorrect Usage: %s\n\n", err.Error())
	if subcommand {
		_ = cli.ShowSubcommandHelp(cmd)
	} else {
		_ = cli.ShowRootCommandHelp(cmd)
	}
	return Exit(err, StatusUsage)
}

// runCommand returns the standard run subcommand.
func (a *App) runCommand() *Subcommand {
	return &Subcommand{
		Name:      "run",
		Usage:     "execute a script",
		ArgsUsage: "script",
		Flags: []Flag{
			&cli.BoolFlag{Name: "verbose", Aliases: []string{"v"}, Usage: "print the transcript of passing sections"},
			&cli.StringFlag{Name: "workdir", Aliases: []string{"C"}, Usage: "run in the directory (default: a temporary directory, removed afterwards)"},
			&cli.BoolFlag{Name: "work", Usage: "print the working directory and keep it"},
			&cli.StringFlag{Name: "netns-dir", Value: ns.DefaultDir, Usage: "directory the ns command resolves named network namespaces in"},
		},
		OnUsageError: onUsageError,
		Action:       a.runAction,
	}
}

// runAction executes one script file: a txtar archive whose comment is the
// program and whose files are fixtures extracted into the working directory.
// The archive is the script format regardless of the file's extension.
func (a *App) runAction(ctx context.Context, cmd *Subcommand) (err error) {
	args := cmd.Args()
	if args.Len() != 1 {
		return Exit(errors.New("run takes exactly one script"), StatusUsage)
	}
	name := args.Get(0)
	archive, err := txtar.ParseFile(name)
	if err != nil {
		return Exit(err, StatusUsage)
	}

	workdir := cmd.String("workdir")
	if workdir != "" {
		if err := checkDir(workdir); err != nil {
			return Exit(err, StatusUsage)
		}
	}
	keep := cmd.Bool("work")
	created := false
	if workdir == "" {
		if workdir, err = os.MkdirTemp("", "testharness-"); err != nil {
			return err
		}
		created = true
	}
	if keep {
		fmt.Fprintf(a.Stderr, "WORK=%s\n", workdir)
	} else if created {
		defer func() {
			if rmErr := os.RemoveAll(workdir); rmErr != nil {
				err = stderrors.Join(err, errors.Errorf("remove working directory %s: %w", workdir, rmErr))
			}
		}()
	}

	// Verbosity is engine configuration: a passing script is silent unless
	// asked otherwise.
	a.engine.Quiet = !cmd.Bool("verbose")

	a.NetNSDir = cmd.String("netns-dir")

	return a.RunScript(ctx, &Run{
		Name:    name,
		Script:  archive,
		Workdir: workdir,
		Log:     a.Stdout,
	})
}

// checkDir reports whether dir is an existing directory.
func checkDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errors.Errorf("%s is not a directory", dir)
	}
	return nil
}
