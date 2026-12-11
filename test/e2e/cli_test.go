//go:build e2e

// CLI e2e: the process-boundary contract of the built binary: exit statuses,
// stream separation, and SIGINT cancellation with orphan reaping.
package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
)

// TestCLIPassFailStatuses pins the exit-status contract through the process
// boundary: 0 for a passing script, 1 for a failing one, 2 for an invocation
// error, and the stream separation around them.
func TestCLIPassFailStatuses(t *testing.T) {
	requireHarness(t)
	passing := writeScript(t, "# pass\n\necho 'hello, world'\nstdout '^hello, world$'\n")
	if code, stdout, stderr := run(t, time.Minute, harness, "run", passing); code != 0 {
		t.Fatalf("exit status %d (stdout %q stderr %q)", code, stdout, stderr)
	} else if strings.Contains(stdout, "> echo") {
		t.Errorf("stdout = %q; want a silent passing script", stdout)
	} else if stderr != "" {
		t.Errorf("stderr = %q; want it empty", stderr)
	}

	failing := writeScript(t, "# fail\n\nexec false\n")
	code, stdout, stderr := run(t, time.Minute, harness, "run", failing)
	if code != 1 {
		t.Fatalf("exit status %d; want 1", code)
	}
	if !strings.Contains(stdout, "> exec false") {
		t.Errorf("stdout = %q; want the failing section", stdout)
	}
	if !strings.Contains(stderr, filepath.Base(failing)) {
		t.Errorf("stderr = %q; want the diagnostic", stderr)
	}

	code, _, stderr = run(t, time.Minute, harness, "run")
	if code != 2 {
		t.Fatalf("exit status %d; want 2", code)
	}
	if !strings.Contains(stderr, "exactly one script") {
		t.Errorf("stderr = %q; want the usage diagnostic", stderr)
	}
}

// TestCLISignalCancellation drives SIGINT through the process boundary while
// a plain subprocess runs: the run exits 128 plus the signal number and the
// subprocess is reaped.
func TestCLISignalCancellation(t *testing.T) {
	requireHarness(t)
	dir := t.TempDir()
	pidPath := filepath.Join(dir, "pid")
	path := writeScript(t, "exec sh -c 'echo $$ > "+pidPath+"; exec sleep 60'\n")
	cmd := start(t, harness, "run", path)
	var pid []byte
	await(t, 20*time.Second, func() bool {
		pid, _ = os.ReadFile(pidPath)
		return len(pid) > 0
	})
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 130 {
			t.Fatalf("exit status: %v; want 130", err)
		}
	case <-time.After(time.Minute):
		_ = killAndWait(t, cmd)
		t.Fatal("the run did not end after SIGINT")
	}
	child := strings.TrimSpace(string(pid))
	await(t, 20*time.Second, func() bool {
		_, err := os.Stat(filepath.Join("/proc", child))
		return os.IsNotExist(err)
	})
}
