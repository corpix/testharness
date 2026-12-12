// Package cli is the process-facing surface of a testharness distribution:
// it dispatches command lines, resolves and validates typed configuration
// files, runs scripts through the configured application, and presents the
// execution to a terminal. The library core it drives — the configured
// application, the script execution, and the configuration types — lives in
// the testharness package; a distribution composes both:
//
//	cli.New(cli.Options[testharness.Config]{}).Main()
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	stderrors "errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"reflect"
	"syscall"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/ext/grpc"
	"git.tatikoma.dev/corpix/testscript"
	urfave "github.com/urfave/cli/v3"
	"go.yaml.in/yaml/v3"
	"golang.org/x/tools/txtar"
)

// The CLI contracts subcommands are written against.
type (
	Subcommand = urfave.Command
	Flag       = urfave.Flag
)

const (
	// StatusPass reports a script that passed, was skipped, or ended in a
	// clean stop.
	StatusPass = 0
	// StatusFailure reports a script that failed, a panicking command, a
	// failed teardown, or a distribution defect.
	StatusFailure = 1
	// StatusUsage reports an invocation or configuration error: nothing
	// executed.
	StatusUsage = 2
)

// A StatusError carries a process exit status for a CLI action: Main exits
// with it. Subcommands return one to select a status other than the failure
// default.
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

// Exit wraps err with the process status Main should use.
func Exit(err error, status int) error { return &StatusError{Status: status, Err: err} }

// Options configures a distribution. Subcommand factories must return new
// command trees so each invocation starts with fresh flags.
type Options[C any] struct {
	Validate    func(*C) error
	Configure   func(*testharness.App, *C) error
	Subcommands []func() *Subcommand
	Stdout      io.Writer
	Stderr      io.Writer
}

// A CLI is the process-facing application. Each dispatch constructs its own
// command tree and initializes an App only for execution actions.
type CLI struct {
	root   func() (*Subcommand, error)
	stderr io.Writer
}

// New builds a CLI for a typed distribution. The standard distribution
// uses Options[testharness.Config]{}. A custom C embeds the standard Config
// with yaml:",inline" alongside its own typed sections.
func New[C testharness.Distribution](opts Options[C]) *CLI {
	if opts.Stdout == nil {
		opts.Stdout = os.Stdout
	}
	if opts.Stderr == nil {
		opts.Stderr = os.Stderr
	}
	opts.Subcommands = append([]func() *Subcommand(nil), opts.Subcommands...)
	return &CLI{stderr: opts.Stderr, root: func() (*Subcommand, error) {
		return cliRoot(opts)
	}}
}

// Run dispatches args (excluding the executable name), without installing
// signal handlers or exiting the process.
func (c *CLI) Run(ctx context.Context, args []string) error {
	root, err := c.root()
	if err != nil {
		return err
	}
	return root.Run(ctx, append([]string{root.Name}, args...))
}

// Main handles process signals, writes diagnostics, and exits.
func (c *CLI) Main() { os.Exit(c.main(os.Args[1:])) }

func (c *CLI) main(args []string) int {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(signals)
	dispatchDone := make(chan struct{})
	interrupted := make(chan os.Signal, 1)
	go func() {
		var sig os.Signal
		select {
		case sig = <-signals:
			// Restore default handling for any later signal, then check
			// whether the dispatch completed while the notification was
			// pending: a run that finished before the signal was accepted
			// returns normally and keeps its own outcome.
			signal.Stop(signals)
			select {
			case <-dispatchDone:
				sig = nil
			default:
				cancel()
			}
		case <-dispatchDone:
		}
		interrupted <- sig
	}()

	err := c.Run(ctx, args)
	close(dispatchDone)
	sig := <-interrupted
	var rendered *renderedFailure
	if err != nil && !errors.As(err, &rendered) {
		w := consoleText{c.stderr}
		fmt.Fprintf(w, "testharness: %v\n", err)
		var usage *usageDiagnostic
		if errors.As(err, &usage) {
			fmt.Fprintf(w, "\n%s", usage.help)
		}
	}
	return exitStatus(err, sig)
}

func exitStatus(err error, sig os.Signal) int {
	if s, ok := sig.(syscall.Signal); ok {
		return 128 + int(s)
	}
	if err == nil {
		return StatusPass
	}
	var rendered *renderedFailure
	if errors.As(err, &rendered) {
		return StatusFailure
	}
	var coded *StatusError
	if errors.As(err, &coded) {
		return coded.Status
	}
	return StatusFailure
}

type appKey struct{}

// AppFromContext returns the configured application in a CLI action.
func AppFromContext(ctx context.Context) (*testharness.App, bool) {
	app, ok := ctx.Value(appKey{}).(*testharness.App)
	return app, ok
}

func cliRoot[C testharness.Distribution](opts Options[C]) (*Subcommand, error) {
	shape := reflect.TypeFor[C]()
	if shape.Kind() != reflect.Struct {
		return nil, errors.New("the distribution configuration must be a struct type")
	}
	if err := validateConfigShape(shape, "", 0); err != nil {
		return nil, err
	}
	validate := func(cfg *C) error {
		if err := (*cfg).StandardConfig().NS.Validate(); err != nil {
			return err
		}
		if err := (*cfg).StandardConfig().GRPC.Validate(); err != nil {
			return err
		}
		if opts.Validate != nil {
			return opts.Validate(cfg)
		}
		return nil
	}
	resolve := func(cmd *Subcommand, useFile bool) (C, error) {
		cfg, err := testharness.Defaults[C]()
		if err != nil {
			return cfg, errors.Errorf("configuration defaults: %w", err)
		}
		if err := validate(&cfg); err != nil {
			return cfg, errors.Errorf("configuration defaults: %w", err)
		}
		if !useFile {
			return cfg, nil
		}
		path, explicit := cmd.String("config"), cmd.IsSet("config")
		loaded, err := loadConfig(path, explicit, &cfg)
		if err != nil {
			return cfg, usageError(cmd, err, false)
		}
		if loaded {
			if err := validate(&cfg); err != nil {
				if !explicit {
					path = "testharness.yaml"
				}
				return cfg, usageError(cmd, errors.Errorf("%s: %w", path, err), false)
			}
		}
		return cfg, nil
	}
	initialize := func(ctx context.Context, cmd *Subcommand) (context.Context, error) {
		cfg, err := resolve(cmd, true)
		if err != nil {
			return ctx, err
		}
		app, err := testharness.New(cfg.StandardConfig())
		if err != nil {
			return ctx, err
		}
		if cmd.IsSet("config") {
			if err := app.Extensions().Override(grpc.Name, grpc.WithConfigDirectory(filepath.Dir(cmd.String("config")))); err != nil {
				return ctx, err
			}
		}
		if opts.Configure != nil {
			if err := opts.Configure(app, &cfg); err != nil {
				return ctx, err
			}
		}
		// Materialize the engine before the action runs, so extension
		// installation failures surface as invocation errors.
		if _, err := app.Engine(); err != nil {
			return ctx, err
		}
		return context.WithValue(ctx, appKey{}, app), nil
	}
	root := &Subcommand{
		Name: "testharness", Usage: "run testscript programs",
		Flags:  []Flag{&urfave.StringFlag{Name: "config", Aliases: []string{"c"}, TakesFile: true, Usage: "load configuration from `PATH`"}},
		Writer: opts.Stdout, ErrWriter: opts.Stderr,
		HideHelpCommand: true, Action: helpOrUnknown, OnUsageError: onUsageError,
		ExitErrHandler: func(context.Context, *Subcommand, error) {},
		Commands:       []*Subcommand{runCommand(initialize), configCommand(resolve)},
	}
	names := map[string]bool{"run": true, "config": true}
	for _, factory := range opts.Subcommands {
		if factory == nil {
			return nil, errors.New("nil subcommand factory")
		}
		cmd := factory()
		if cmd == nil {
			return nil, errors.New("nil CLI subcommand")
		}
		for _, name := range append([]string{cmd.Name}, cmd.Aliases...) {
			if name == "" || names[name] {
				return nil, errors.Errorf("empty or duplicate CLI subcommand name %q", name)
			}
			names[name] = true
		}
		bindActions(cmd, initialize)
		root.Commands = append(root.Commands, cmd)
	}
	return root, nil
}

func bindActions(cmd *Subcommand, initialize urfave.BeforeFunc) {
	cmd.HideHelpCommand = true
	if cmd.OnUsageError == nil {
		cmd.OnUsageError = onUsageError
	}
	if action := cmd.Action; action != nil {
		cmd.Action = func(ctx context.Context, cmd *Subcommand) error {
			ctx, err := initialize(ctx, cmd)
			if err != nil {
				return err
			}
			return action(ctx, cmd)
		}
	}
	for _, child := range cmd.Commands {
		bindActions(child, initialize)
	}
}

func helpOrUnknown(_ context.Context, cmd *Subcommand) error {
	if cmd.Args().Present() {
		return usageError(cmd, errors.Errorf("unknown command %q", cmd.Args().First()), true)
	}
	return showHelp(cmd)
}

func showHelp(cmd *Subcommand) error {
	if cmd == cmd.Root() {
		return urfave.ShowRootCommandHelp(cmd)
	}
	if len(cmd.VisibleCommands()) == 0 {
		return urfave.ShowCommandHelp(context.Background(), cmd.Lineage()[1], cmd.Name)
	}
	return urfave.ShowSubcommandHelp(cmd)
}

type usageDiagnostic struct {
	error
	help string
}

func (e *usageDiagnostic) Unwrap() error { return e.error }

// urfave supplies whether the failing command is a subcommand, which is not
// the policy decision about whether to include help in the diagnostic.
func onUsageError(_ context.Context, cmd *Subcommand, err error, _ bool) error {
	return usageError(cmd, err, true)
}

func usageError(cmd *Subcommand, err error, includeHelp bool) error {
	if !includeHelp {
		return Exit(err, StatusUsage)
	}
	// Capture the same help that --help displays. Run returns it with the
	// failure and Main sends it to stderr after the diagnostic.
	var help bytes.Buffer
	root := cmd.Root()
	writer := root.Writer
	root.Writer = &help
	defer func() { root.Writer = writer }()
	if helpErr := showHelp(cmd); helpErr != nil {
		return Exit(stderrors.Join(err, helpErr), StatusUsage)
	}
	return Exit(&usageDiagnostic{error: err, help: help.String()}, StatusUsage)
}

func runCommand(initialize urfave.BeforeFunc) *Subcommand {
	return &Subcommand{
		Name: "run", Usage: "execute a script", ArgsUsage: "SCRIPT",
		Description:     "Executes one txtar script. --verbose and --quiet are mutually exclusive.",
		HideHelpCommand: true, OnUsageError: onUsageError,
		Flags: []Flag{
			&urfave.BoolFlag{Name: "verbose", Aliases: []string{"v"}, Usage: "stream the execution transcript"},
			&urfave.BoolFlag{Name: "quiet", Aliases: []string{"q"}, Usage: "show failure diagnostics only"},
			&urfave.StringFlag{Name: "workdir", Aliases: []string{"C"}, TakesFile: true, Usage: "use existing `DIR` instead of a temporary directory"},
			&urfave.BoolFlag{Name: "work", Usage: "print the working directory and keep it"},
		},
		Action: func(ctx context.Context, cmd *Subcommand) error {
			if cmd.Args().Len() != 1 {
				return usageError(cmd, errors.New("run requires exactly one SCRIPT"), true)
			}
			if cmd.Bool("verbose") && cmd.Bool("quiet") {
				return usageError(cmd, errors.New("--verbose and --quiet cannot be combined"), true)
			}
			ctx, err := initialize(ctx, cmd)
			if err != nil {
				return err
			}
			return runAction(ctx, cmd)
		},
	}
}

func configCommand[C any](resolve func(*Subcommand, bool) (C, error)) *Subcommand {
	group := &Subcommand{
		Name: "config", Usage: "inspect or validate configuration",
		HideHelpCommand: true, OnUsageError: onUsageError, Action: helpOrUnknown,
	}
	for _, spec := range []struct {
		name, usage string
	}{
		{"show", "print effective configuration as YAML"},
		{"defaults", "print default configuration as YAML"},
		{"validate", "validate the selected configuration"},
		{"schema", "print the configuration JSON Schema"},
	} {
		group.Commands = append(group.Commands, &Subcommand{
			Name: spec.name, Usage: spec.usage, HideHelpCommand: true, OnUsageError: onUsageError,
			Action: func(_ context.Context, cmd *Subcommand) error {
				if cmd.Args().Present() {
					return usageError(cmd, errors.New("unexpected positional arguments"), true)
				}
				w := cmd.Root().Writer
				if spec.name == "schema" {
					cfg, err := resolve(cmd, false)
					if err != nil {
						return err
					}
					schema, err := configSchema(cfg)
					if err != nil {
						return err
					}
					enc := json.NewEncoder(w)
					enc.SetIndent("", "  ")
					return enc.Encode(schema)
				}
				cfg, err := resolve(cmd, spec.name != "defaults")
				if err != nil || spec.name == "validate" {
					return err
				}
				enc := yaml.NewEncoder(w)
				enc.SetIndent(2)
				return stderrors.Join(enc.Encode(cfg), enc.Close())
			},
		})
	}
	return group
}

func runAction(ctx context.Context, cmd *Subcommand) error {
	name := cmd.Args().First()
	archive, err := txtar.ParseFile(name)
	if err != nil {
		return usageError(cmd, err, false)
	}

	workdir := cmd.String("workdir")
	if cmd.IsSet("workdir") {
		info, err := os.Stat(workdir)
		if err != nil {
			return usageError(cmd, err, false)
		}
		if !info.IsDir() {
			return usageError(cmd, errors.Errorf("%s is not a directory", workdir), false)
		}
	} else {
		workdir, err = os.MkdirTemp("", "testharness-")
		if err != nil {
			return err
		}
	}
	stdout, stderr := cmd.Root().Writer, cmd.Root().ErrWriter
	if cmd.Bool("work") {
		if _, err := fmt.Fprintf(consoleText{stderr}, "WORK=%s\n", workdir); err != nil {
			return err
		}
	}

	verbose := cmd.Bool("verbose")
	log := stderr
	if verbose {
		log = stdout
	}
	app, _ := AppFromContext(ctx)
	start := time.Now()
	result, runErr := app.RunScript(ctx, &testharness.Run{
		Name: name, Script: archive, Workdir: workdir,
		Log: consoleText{log}, FailuresOnly: !verbose,
	})
	if !cmd.IsSet("workdir") && !cmd.Bool("work") {
		if errors.Is(runErr, testscript.ErrShutdownIncomplete) {
			if _, err := fmt.Fprintf(consoleText{stderr}, "WORK=%s (retained after incomplete shutdown)\n", workdir); err != nil {
				runErr = stderrors.Join(runErr, err)
			}
		} else if err := os.RemoveAll(workdir); err != nil {
			runErr = stderrors.Join(runErr, errors.Errorf("remove working directory %s: %w", workdir, err))
		}
	}
	elapsed := time.Since(start)
	if runErr != nil {
		if writeErr := printResult(stderr, "FAIL", name, elapsed, runErr.Error()); writeErr != nil {
			return Exit(stderrors.Join(runErr, writeErr), StatusFailure)
		}
		return &renderedFailure{cause: runErr}
	}
	if cmd.Bool("quiet") {
		return nil
	}
	if result.Skipped {
		return printResult(stdout, "SKIP", name, elapsed, "")
	}
	return printResult(stdout, "PASS", name, elapsed, result.Reason)
}

// renderedFailure has already been reported to stderr. Its own status
// overrides status errors returned by extension commands.
type renderedFailure struct{ cause error }

func (f *renderedFailure) Error() string { return f.cause.Error() }
func (f *renderedFailure) Unwrap() error { return f.cause }
