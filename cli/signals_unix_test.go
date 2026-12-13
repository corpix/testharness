//go:build unix

package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/testharness"

	"git.tatikoma.dev/corpix/testscript"
)

func TestSecondSignalTerminatesStalledRun(t *testing.T) {
	const child = "TESTHARNESS_SIGNAL_CHILD"
	if mode := os.Getenv(child); mode != "" {
		path := os.Getenv("TESTHARNESS_SIGNAL_SCRIPT")
		app := New(Options[testharness.Config]{
			Subcommands: []func() *Subcommand{func() *Subcommand {
				return &Subcommand{Name: "drive", Action: func(ctx context.Context, _ *Subcommand) error {
					go func() {
						<-ctx.Done()
						fmt.Println("rearmed")
					}()
					data, err := os.ReadFile(path)
					if err != nil {
						return err
					}
					app, _ := AppFromContext(ctx)
					_, runErr := app.RunScript(
						ctx,
						&testharness.Run{Script: &testharness.Archive{Comment: data}, Workdir: filepath.Dir(path)},
					)
					return runErr
				}}
			}},
			Configure: func(app *testharness.App, _ *testharness.Config) error {
				engine, err := app.Engine()
				if err != nil {
					return err
				}
				return engine.Register(
					"stall",
					testscript.Command(
						testharness.CmdUsage{},
						testscript.Both(func(inv *testharness.Invocation) (testharness.Task, error) {
							background := inv.Background
							return func(ctx context.Context) (string, string, error) {
								if background {
									// The root close starts once the script ends and
									// cancels this operation before either signal.
									<-ctx.Done()
								}
								fmt.Println("ready")
								select {}
							}, nil
						}),
					),
				)
			},
		})
		os.Exit(app.main([]string{"drive"}))
	}
	for _, mode := range []struct{ name, script string }{
		{"foreground", "stall\n"},
		{"teardown", "stall &worker\n"},
	} {
		t.Run(mode.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "script.txtar")
			if err := os.WriteFile(path, []byte(mode.script), 0o600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSecondSignalTerminatesStalledRun$")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), child+"="+mode.name, "TESTHARNESS_SIGNAL_SCRIPT="+path)
			cmd.Stderr = os.Stderr
			pipe, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			reaped := false
			defer func() {
				if !reaped {
					cmd.Process.Kill()
					cmd.Wait()
				}
			}()
			lines := bufio.NewScanner(pipe)
			for _, step := range []struct {
				marker string
				signal syscall.Signal
			}{{"ready", syscall.SIGINT}, {"rearmed", syscall.SIGTERM}} {
				if !lines.Scan() || lines.Text() != step.marker {
					t.Fatalf("expected %q, got %q: %v", step.marker, lines.Text(), lines.Err())
				}
				if err := cmd.Process.Signal(step.signal); err != nil {
					t.Fatal(err)
				}
			}
			err = cmd.Wait()
			reaped = true
			exit, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("wait = %v; want second-signal termination", err)
			}
			status := exit.Sys().(syscall.WaitStatus)
			if !status.Signaled() || status.Signal() != syscall.SIGTERM {
				t.Fatalf("wait status = %v; want SIGTERM", status)
			}
		})
	}
}
