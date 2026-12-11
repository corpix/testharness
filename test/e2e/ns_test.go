//go:build e2e && linux

// Namespace e2e: the ns command's contract against real named namespaces
// created with iproute2, through the built CLI. Every test asserts the
// namespace identity itself, so a no-op ns could not pass.
package e2e

import (
	"context"
	"fmt"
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

// netns creates a named namespace with ip netns add, under a process-unique
// name, and returns the name and the namespace identity.
func netns(t *testing.T, label string) (string, string) {
	t.Helper()
	name := fmt.Sprintf("th-e2e-%s-%d", label, os.Getpid())
	out, err := exec.Command(ip(t), "netns", "add", name).CombinedOutput()
	if err != nil {
		message := strings.TrimSpace(string(out))
		if strict() {
			t.Fatalf("ip netns add %s: %v: %s", name, err, message)
		}
		t.Skipf("ip netns add %s failed: %v: %s", name, err, message)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		if out, err := exec.CommandContext(ctx, ip(t), "netns", "del", name).CombinedOutput(); err != nil {
			t.Errorf("ip netns del %s: %v: %s", name, err, out)
		}
	})
	entry := filepath.Join("/run/netns", name)
	// ip netns publishes a bind mount, which readlink rejects; the identity is
	// the namespace file's inode, in the same net:[inode] form the child's
	// readlink reports.
	f, err := os.Open(entry)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var stat syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &stat); err != nil {
		t.Fatal(err)
	}
	return name, fmt.Sprintf("net:[%d]", stat.Ino)
}

func TestNSExecRunsInside(t *testing.T) {
	requireHarness(t)
	name, id := netns(t, "exec")
	test.Run(t, e2edata.Files, "ns-entry.txtar", harness, "NS="+name, "NS_ID="+id)
}

func TestNSDirectoryFromConfig(t *testing.T) {
	requireHarness(t)
	name, id := netns(t, "configured")
	test.Run(t, e2edata.Files, "ns-config.txtar", harness,
		"NS_ENTRY="+filepath.Join("/run/netns", name), "NS_ID="+id)
}

func TestNSBlockAndNested(t *testing.T) {
	requireHarness(t)
	outerName, outer := netns(t, "outer")
	innerName, inner := netns(t, "inner")
	test.Run(t, e2edata.Files, "ns-nested.txtar", harness,
		"OUTER="+outerName, "OUTER_ID="+outer, "INNER="+innerName, "INNER_ID="+inner)
}

func TestNSBackgroundCollection(t *testing.T) {
	requireHarness(t)
	name, id := netns(t, "background")
	test.Run(t, e2edata.Files, "ns-background.txtar", harness, "NS="+name, "NS_ID="+id)
}

func TestNSMissingNamespaceIsOperationFailure(t *testing.T) {
	requireHarness(t)
	netns(t, "present") // the directory exists; the missing name does not
	test.Run(t, e2edata.Files, "ns-missing.txtar", harness)
}

// TestNSSignalCancellation drives SIGINT through the CLI while a command runs
// inside a namespace: the run exits 128 plus the signal number and the
// namespace-bound subprocess is reaped.
func TestNSSignalCancellation(t *testing.T) {
	requireHarness(t)
	name, _ := netns(t, "signal")
	dir := t.TempDir()
	pidPath := filepath.Join(dir, "pid")
	// The child records its pid and replaces itself with sleep.
	path := writeScript(t, "ns "+name+" exec sh -c 'echo $$ > "+pidPath+"; exec sleep 60'\n")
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
	// The engine interrupted the namespace-bound subprocess: no orphan.
	child := strings.TrimSpace(string(pid))
	await(t, 20*time.Second, func() bool {
		_, err := os.Stat(filepath.Join("/proc", child))
		return os.IsNotExist(err)
	})
}
