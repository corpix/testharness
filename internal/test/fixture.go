// Package test provides fixture and namespace helpers for harness tests.
package test

import (
	"context"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testscript"
	"golang.org/x/tools/txtar"
)

// Run executes one archive against the built binary. It follows the external
// contract — the standard toolbox, extension registration before the engine
// materializes, RunScript teardown — with three deliberate runner-only
// deviations: every fixture runs under a one-minute deadline, with a private
// TMPDIR; and a fixture that executes no statements fails instead of
// skipping.
func Run(t *testing.T, fixtures fs.FS, name, binary string, env ...string) {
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
	app.Extensions().MustRegister(&commandExtension{name: "self", cmd: selfCommand(binary)})
	app.Extensions().MustRegister(&commandExtension{name: "binary", cmd: binaryCommand(binary)})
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

// commandExtension adapts a test-only script command to the extension
// contract, so the fixture runner registers the way a distribution does:
// through the application's registry before the engine materializes.
type commandExtension struct {
	name string
	cmd  testscript.Cmd
}

func (e *commandExtension) Name() string { return e.name }

func (e *commandExtension) Install(engine *testscript.Engine) error {
	return engine.Register(e.name, e.cmd)
}

// binaryCommand materializes the binary under test as a file in the working
// directory, so fixtures can use it as data — rename it through a symlink,
// compare it, execute it directly.
func binaryCommand(binary string) testscript.Cmd {
	return testscript.Command(testscript.CmdUsage{
		Summary: "copy the testharness binary under test into the working directory",
		Args:    "[NAME]",
	}, func(inv *testscript.Invocation) (testscript.Task, error) {
		name := "testharness"
		switch len(inv.Args) {
		case 0:
		case 1:
			name = inv.Args[0]
		default:
			return nil, testscript.ErrUsage
		}
		src, err := os.Open(binary)
		if err != nil {
			return nil, errors.Errorf("open binary: %w", err)
		}
		defer src.Close()
		dst, err := os.OpenFile(filepath.Join(inv.State.Getwd(), name), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o755)
		if err != nil {
			return nil, errors.Errorf("create %s: %w", name, err)
		}
		if _, err := io.Copy(dst, src); err != nil {
			dst.Close()
			return nil, errors.Errorf("copy binary: %w", err)
		}
		if err := dst.Close(); err != nil {
			return nil, errors.Errorf("close %s: %w", name, err)
		}
		return nil, nil
	})
}

// selfCommand runs the testharness binary under test: it delegates child
// execution to the engine's exec command with output capture, compares the
// child's exit status with the expected one, and exposes both streams to the
// script's assertions.
func selfCommand(binary string) testscript.Cmd {
	return testscript.Command(testscript.CmdUsage{
		Summary: "run the testharness binary with an expected exit status",
		Args:    "STATUS [ARG...]",
	}, func(inv *testscript.Invocation) (testscript.Task, error) {
		if len(inv.Args) == 0 {
			return nil, testscript.ErrUsage
		}
		want, err := strconv.Atoi(inv.Args[0])
		if err != nil || want < 0 || want > 255 {
			return nil, testscript.Usage(errors.Errorf("invalid exit status %q", inv.Args[0]))
		}
		args := []testscript.Arg{testscript.Literal(binary)}
		for _, arg := range inv.Args[1:] {
			args = append(args, testscript.Literal(arg))
		}
		result := inv.Invoke(testscript.Call{Name: "exec", Args: args, CaptureOutput: true})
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
	})
}
