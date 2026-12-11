// Binary tests: the built executable is the unit. They pin the CLI contract
// end to end — exit statuses, stream separation, the application name, the
// working directory flags, and signal cancellation — which no in-process test
// can observe across the process boundary. The binary is built once for the
// suite.
package main

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/testharness/internal/test"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "testharness-bin-")
	if err != nil {
		panic(err)
	}
	bin = filepath.Join(dir, "testharness")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		fmt.Fprintf(os.Stderr, "go build: %v: %s\n", err, out)
		os.Exit(1)
	}
	code := m.Run()
	// RemoveAll before Exit: a defer would never run.
	os.RemoveAll(dir)
	os.Exit(code)
}

func TestBinaryFixtures(t *testing.T) {
	fixtures := os.DirFS(filepath.Join("..", "..", "test", "data", "cli"))
	names, err := fs.Glob(fixtures, "*.txtar")
	if err != nil {
		t.Fatal(err)
	}
	if len(names) == 0 {
		t.Fatal("no CLI fixtures found")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			test.Run(t, fixtures, name, bin)
		})
	}
}

// TestBinaryHelpKeepsName pins that the CLI presents itself as testharness
// even when the executable is renamed: the application name is configuration,
// not argv[0].
func TestBinaryHelpKeepsName(t *testing.T) {
	renamed := filepath.Join(t.TempDir(), "renamed")
	if err := os.Symlink(bin, renamed); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(renamed, "--help")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("--help: %v (stderr %q)", err, &stderr)
	}
	if !strings.Contains(stdout.String(), "testharness - run testscript programs") {
		t.Errorf("--help stdout = %q; want the application name", &stdout)
	}
	if strings.Contains(stdout.String(), "renamed") {
		t.Errorf("--help stdout = %q; want no trace of the executable name", &stdout)
	}
}

func TestBinaryWorkdir(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "TMPDIR="+dir)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("%v: %v (stderr %q)", args, err, &stderr)
		}
		return stderr.String()
	}

	script := writeScript(t, "mkdir marker\n")
	stderr := run("run", "--work", script)
	prefix := "WORK="
	if !strings.HasPrefix(stderr, prefix) {
		t.Fatalf("stderr = %q; want the working directory", stderr)
	}
	work := strings.TrimSpace(strings.TrimPrefix(stderr, prefix))
	if _, err := os.Stat(filepath.Join(work, "marker")); err != nil {
		t.Errorf("kept working directory %s: %v", work, err)
	}

	run("run", writeScript(t, "echo hi\n"))
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || filepath.Join(dir, entries[0].Name()) != work {
		t.Errorf("temporary directories = %v; want only %s", entries, work)
	}
}

// TestBinarySignalCancellation pins the process boundary: SIGINT cancels the
// run, the engine interrupts its subprocesses, and the exit status is 128 plus
// the signal number.
func TestBinarySignalCancellation(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "sig.txtar")
	// The child records its pid and replaces itself with sleep, so the test can
	// check that cancellation reached it.
	text := "exec sh -c 'echo $$ > pid; exec sleep 60'\n"
	if err := os.WriteFile(script, []byte(text), 0666); err != nil {
		t.Fatal(err)
	}

	cmd := exec.Command(bin, "run", "-C", dir, script)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	var pid []byte
	var err error
	for {
		if pid, err = os.ReadFile(filepath.Join(dir, "pid")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			cmd.Process.Kill()
			t.Fatal("the script never started its subprocess")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		ee, ok := err.(*exec.ExitError)
		if !ok || ee.ExitCode() != 130 {
			t.Fatalf("exit status: %v; want 130", err)
		}
	case <-time.After(10 * time.Second):
		cmd.Process.Kill()
		t.Fatal("the run did not end after SIGINT")
	}

	// The engine interrupted the subprocess: no orphan sleep survives.
	child := strings.TrimSpace(string(pid))
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join("/proc", child)); os.IsNotExist(err) {
			return
		}
	}
	t.Errorf("subprocess %s survived the canceled run", child)
}

func writeScript(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.txtar")
	if err := os.WriteFile(path, []byte(text), 0666); err != nil {
		t.Fatal(err)
	}
	return path
}
