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
	"git.tatikoma.dev/corpix/testharness/internal/test"
	"git.tatikoma.dev/corpix/testharness/test/data/e2e"
)

func TestCLISmoke(t *testing.T) {
	requireHarness(t)
	test.Run(t, e2edata.Files, "cli.txtar", harness)
}

// TestCLISignalCancellation drives SIGINT through the process boundary while
// a plain subprocess runs: the run exits 128 plus the signal number and the
// subprocess is reaped.
func TestCLISignalCancellation(t *testing.T) {
	requireHarness(t)
	dir := t.TempDir()
	pidPath := filepath.Join(dir, "pid")
	path := writeScript(t, "exec sh -c 'echo $$ > "+pidPath+"; exec sleep 60'\n")
	cmd, done := start(t, harness, "run", path)
	var pid []byte
	await(t, 20*time.Second, func() bool {
		pid, _ = os.ReadFile(pidPath)
		return len(pid) > 0
	})
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var ee *exec.ExitError
		if !errors.As(err, &ee) || ee.ExitCode() != 130 {
			t.Fatalf("exit status: %v; want 130", err)
		}
	case <-time.After(time.Minute):
		cmd.Process.Kill()
		t.Fatal("the run did not end after SIGINT")
	}
	child := strings.TrimSpace(string(pid))
	await(t, 20*time.Second, func() bool {
		_, err := os.Stat(filepath.Join("/proc", child))
		return os.IsNotExist(err)
	})
}
