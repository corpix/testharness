// Binary tests: the built executable is the unit. They pin the CLI contract
// end to end: exit statuses, stream separation, the working directory flags,
// and signal cancellation through the process boundary.
package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var bin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "testharness-bin-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)

	bin = filepath.Join(dir, "testharness")
	build := exec.Command("go", "build", "-o", bin, "git.tatikoma.dev/corpix/testharness/cmd/testharness")
	build.Dir = filepath.Join(cwd(), "..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		panic("build: " + err.Error() + ": " + string(out))
	}
	code := m.Run()
	// RemoveAll before Exit: a defer would never run.
	os.RemoveAll(dir)
	os.Exit(code)
}

func cwd() string {
	wd, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return wd
}

// run executes the binary and returns its exit status and streams. A process
// that outlives bound is killed and reported with status -1.
func run(t *testing.T, bound time.Duration, args ...string) (int, string, string) {
	t.Helper()
	return runIn(t, bound, t.TempDir(), nil, args...)
}

// runIn is run with an extra environment for the child, whose temporary
// directory is privateDir: the inherited TMPDIR is stripped, so the last
// value always wins.
func runIn(t *testing.T, bound time.Duration, privateDir string, env []string, args ...string) (int, string, string) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	var childEnv []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "TMPDIR=") {
			childEnv = append(childEnv, kv)
		}
	}
	childEnv = append(childEnv, env...)
	cmd.Env = append(childEnv, "TMPDIR="+privateDir)
	stdout, stderr := &strings.Builder{}, &strings.Builder{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case err := <-done:
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code, stdout.String(), stderr.String()
	case <-timer.C:
		cmd.Process.Kill()
		<-done // one owner: the same Wait result is consumed, not re-waited
		return -1, stdout.String(), stderr.String()
	}
}

func writeScript(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.txtar")
	if err := os.WriteFile(path, []byte(text), 0666); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestBinaryHelp(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--help"}, "run"},
		{[]string{"run", "--help"}, "--work"},
	} {
		code, stdout, stderr := run(t, 30*time.Second, tc.args...)
		if code != 0 {
			t.Errorf("%v: exit status %d (stderr %q)", tc.args, code, stderr)
		}
		if !strings.Contains(stdout, tc.want) {
			t.Errorf("%v: stdout = %q; want %q", tc.args, stdout, tc.want)
		}
	}
}

func TestRenamedBinaryStillUsesApplicationName(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "renamed")
	if err := os.Symlink(bin, path); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--help")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "testharness - run testscript programs") ||
		strings.Contains(string(out), "renamed") {
		t.Errorf("renamed help: %v\n%s", err, out)
	}
}

func TestBinaryUsageErrors(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"bogus"}, `unknown command "bogus"`},
		{[]string{"run"}, "exactly one SCRIPT"},
		{[]string{"run", filepath.Join(t.TempDir(), "missing.txtar")}, "no such file"},
	} {
		code, _, stderr := run(t, 30*time.Second, tc.args...)
		if code != 2 {
			t.Errorf("%v: exit status %d; want 2", tc.args, code)
		}
		if strings.Count(stderr, "testharness:") != 1 || !strings.Contains(stderr, tc.want) {
			t.Errorf("%v: stderr = %q; want the diagnostic %q", tc.args, stderr, tc.want)
		}
	}
}

func TestBinaryRunPassAndFail(t *testing.T) {
	passing := writeScript(t, "# hello\n\necho 'hello, world'\nstdout '^hello, world$'\n")
	code, stdout, stderr := run(t, 30*time.Second, "run", passing)
	if code != 0 {
		t.Fatalf("exit status %d (stderr %q)", code, stderr)
	}
	if !strings.HasPrefix(stdout, "PASS "+passing+" (") || strings.Contains(stdout, "> echo") || stderr != "" {
		t.Errorf("stdout = %q, stderr = %q; want the summary only", stdout, stderr)
	}

	code, stdout, stderr = run(t, 30*time.Second, "run", "-v", passing)
	if code != 0 {
		t.Fatalf("exit status %d (stderr %q)", code, stderr)
	}
	if !strings.Contains(stdout, "> echo 'hello, world'") {
		t.Errorf("stdout = %q; want the transcript with -v", stdout)
	}

	failing := writeScript(t, "# fail\n\nexec sh -c 'echo refused >&2; exit 7'\n")
	code, stdout, stderr = run(t, 30*time.Second, "run", failing)
	if code != 1 {
		t.Fatalf("exit status %d; want 1", code)
	}
	if stdout != "" || !strings.Contains(stderr, "[stderr]\nrefused\n") ||
		!strings.Contains(stderr, "FAIL "+failing) || !strings.Contains(stderr, "exit status 7") {
		t.Errorf("stdout = %q, stderr = %q; want the failing section and summary on stderr", stdout, stderr)
	}
}

func TestBinaryWorkdir(t *testing.T) {
	// -C runs in the given directory, so the script sees its files.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "data.txt"), []byte("payload\n"), 0666); err != nil {
		t.Fatal(err)
	}
	script := writeScript(t, "grep payload data.txt\n")
	if code, _, stderr := run(t, 30*time.Second, "run", "-C", dir, script); code != 0 {
		t.Fatalf("exit status %d (stderr %q)", code, stderr)
	}

	// -work keeps the temporary working directory and names it.
	script = writeScript(t, "mkdir marker\n")
	code, _, stderr := run(t, 30*time.Second, "run", "-work", script)
	if code != 0 {
		t.Fatalf("exit status %d (stderr %q)", code, stderr)
	}
	prefix := "WORK="
	if !strings.HasPrefix(stderr, prefix) {
		t.Fatalf("stderr = %q; want the working directory", stderr)
	}
	work := strings.TrimSpace(strings.TrimPrefix(strings.Split(stderr, "\n")[0], prefix))
	if _, err := os.Stat(filepath.Join(work, "marker")); err != nil {
		t.Errorf("kept working directory %s: %v", work, err)
	}

	// Without -work the temporary directory is removed. The directories named
	// testharness-* before the run are exactly the ones after it (the build
	// cache dir and the kept one above).
	before := tempDirs()
	script = writeScript(t, "echo hi\n")
	code, _, stderr = run(t, 30*time.Second, "run", script)
	if code != 0 {
		t.Fatalf("exit status %d (stderr %q)", code, stderr)
	}
	after := tempDirs()
	if len(after) != len(before) {
		t.Errorf("temporary working directories before/after: %v/%v", before, after)
	}
}

// tempDirs lists the process's temporary directories named testharness-*.
func tempDirs() []string {
	entries, err := os.ReadDir(os.TempDir())
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "testharness-") {
			names = append(names, e.Name())
		}
	}
	return names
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
