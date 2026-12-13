// Package test provides the fixture runner for harness tests.
package test

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/tools/txtar"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testscript"
)

// RunCLIDriver runs a driver archive in process. Its self command starts the
// tested binary and captures its exit status and streams. Driver statements
// use the engine's built-in commands and have a one-minute deadline.
func RunCLIDriver(t *testing.T, fixtures fs.FS, name, binary string, env ...string) {
	t.Helper()
	data, err := fs.ReadFile(fixtures, name)
	if err != nil {
		t.Fatal(err)
	}
	binary, err = filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := testharness.Defaults[testharness.Config]()
	if err != nil {
		t.Fatal(err)
	}
	app, err := testharness.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	// The driver inspects the child CLI. Extension commands belong in the
	// child's script, where they exercise the tested binary.
	for _, name := range app.Extensions().Names() {
		app.Extensions().MustUnregister(name)
	}
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Register("self", selfCommand(binary)); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	var log strings.Builder
	result, err := app.RunScript(ctx, &testharness.Run{
		Name: name, Script: txtar.Parse(data), Workdir: t.TempDir(), Log: &log,
		// On failure the fixture reports the failing section, not the whole
		// transcript: passing sections are noise around the diff that matters.
		FailuresOnly: true,
		Environ:      append(append(os.Environ(), env...), "TMPDIR="+t.TempDir()),
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, &log)
	}
	if result.Skipped {
		t.Fatalf("fixture executed no statements\n%s", &log)
	}
}

// selfCommand runs the testharness binary under test: it delegates child
// execution to the engine's exec command with output capture, compares the
// child's exit status with the expected one — which the engine's exec cannot
// express, since a negated statement tolerates any failure — and exposes both
// streams to the script's assertions. With -as, the child runs through a
// symlink of that name in the working directory, so a fixture observes the
// behavior under a renamed executable.
func selfCommand(binary string) testscript.Cmd {
	return testscript.Command(testscript.CmdUsage{
		Summary: "run the testharness binary with an expected exit status",
		Args:    "STATUS [-as NAME] [ARG...]",
		Detail: []string{
			"-as NAME runs the executable through a symlink of that name in the working directory.",
		},
	}, testscript.Handlers{Foreground: func(inv *testscript.Invocation) (testscript.Task, error) {
		args := inv.Args
		want, err := strconv.Atoi(args[0])
		if err != nil || want < 0 || want > 255 {
			return nil, testscript.Usage(errors.Errorf("invalid exit status %q", args[0]))
		}
		args = args[1:]
		if len(args) >= 2 && args[0] == "-as" {
			name := args[1]
			if name == "" || strings.ContainsRune(name, '/') {
				return nil, testscript.Usage(errors.Errorf("invalid name %q", name))
			}
			link := filepath.Join(inv.State.Getwd(), name)
			os.Remove(link)
			if err := os.Symlink(binary, link); err != nil {
				return nil, errors.Errorf("symlink %s: %w", name, err)
			}
			binary, args = link, args[2:]
		}
		child := []testscript.Arg{testscript.Literal(binary)}
		for _, arg := range args {
			child = append(child, testscript.Literal(arg))
		}
		result := inv.Invoke(testscript.Call{Name: "exec", Args: child, CaptureOutput: true})
		got := 0
		if result.Err != nil {
			var exit *exec.ExitError
			if !errors.As(result.Err, &exit) || exit.ExitCode() < 0 {
				return nil, errors.Errorf("testharness execution: %w\nstdout: %q\nstderr: %q",
					result.Err, result.Stdout, result.Stderr)
			}
			got = exit.ExitCode()
		}
		if err := inv.Context().Err(); err != nil {
			return nil, errors.Errorf("testharness execution: %w\nstdout: %q\nstderr: %q",
				err, result.Stdout, result.Stderr)
		}
		return func(context.Context) (string, string, error) {
			if got != want {
				return result.Stdout, result.Stderr, errors.Errorf("testharness exit status %d, want %d", got, want)
			}
			return result.Stdout, result.Stderr, nil
		}, nil
	}})
}
