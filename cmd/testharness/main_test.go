// Binary tests: the built executable is the unit. They pin the CLI contract
// end to end — exit statuses, stream separation, the application name, the
// and working directory flags. The binary is built once for the suite.
package main

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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
			test.RunCLIDriver(t, fixtures, name, bin)
		})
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

func writeScript(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.txtar")
	if err := os.WriteFile(path, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}
	return path
}
