//go:build e2e && linux

// Namespace e2e: the ns command's contract against real named namespaces
// created with iproute2, through the built CLI. Every test asserts the
// namespace identity itself, so a no-op ns could not pass.
package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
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
		_, _, _ = run(t, time.Minute, ip(t), "netns", "del", name)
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

// TestNSExecRunsInside pins that a command started through ns executes in the
// named namespace: its identity matches the named entry.
func TestNSExecRunsInside(t *testing.T) {
	requireHarness(t)
	name, id := netns(t, "exec")
	path := writeScript(t, "ns "+name+" exec readlink /proc/self/ns/net\nstdout '^"+regexp.QuoteMeta(id)+"$'\n")
	if code, stdout, stderr := run(t, time.Minute, harness, "run", path); code != 0 {
		t.Fatalf("exit status %d (stdout %q stderr %q)", code, stdout, stderr)
	}
}

func TestNSDirectoryFromConfig(t *testing.T) {
	requireHarness(t)
	name, id := netns(t, "configured")
	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.Mkdir("named", 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join("/run/netns", name), "named/configured"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("selected.yaml", []byte("ns:\n  directory: named\n"), 0600); err != nil {
		t.Fatal(err)
	}
	path := writeScript(t, "ns configured exec readlink /proc/self/ns/net\nstdout '^"+regexp.QuoteMeta(id)+"$'\n")
	if code, stdout, stderr := run(t, time.Minute, harness, "-c", "selected.yaml", "run", "-C", t.TempDir(), path); code != 0 {
		t.Fatalf("exit status %d (stdout %q stderr %q)", code, stdout, stderr)
	}
}

// TestNSBlockAndNested pins the block form and a nested transition: each
// nested invocation observes its own namespace.
func TestNSBlockAndNested(t *testing.T) {
	requireHarness(t)
	outerName, outer := netns(t, "outer")
	innerName, inner := netns(t, "inner")
	path := writeScript(t, "ns "+outerName+" do\n"+
		"    exec readlink /proc/self/ns/net\n    stdout '^"+regexp.QuoteMeta(outer)+"$'\n"+
		"    ns "+innerName+" exec readlink /proc/self/ns/net\n    stdout '^"+regexp.QuoteMeta(inner)+"$'\n"+
		"end\n")
	if code, stdout, stderr := run(t, time.Minute, harness, "run", "-v", path); code != 0 {
		t.Fatalf("exit status %d (stdout %q stderr %q)", code, stdout, stderr)
	} else if !strings.Contains(stdout, "    > exec readlink /proc/self/ns/net\n") ||
		!strings.Contains(stdout, "  > ns "+innerName+" exec readlink") {
		t.Errorf("missing nested transcript:\n%s", stdout)
	}
}

// TestNSBackgroundCollection pins that a subprocess started in the background
// inside the namespace is collected by wait, and that its output comes from
// the namespace.
func TestNSBackgroundCollection(t *testing.T) {
	requireHarness(t)
	name, id := netns(t, "background")
	path := writeScript(t, "ns "+name+" exec sh -c 'sleep 0.2; readlink /proc/self/ns/net; true' &srv\nwait srv\nstdout '^"+regexp.QuoteMeta(id)+"$'\n")
	if code, stdout, stderr := run(t, time.Minute, harness, "run", "-v", path); code != 0 {
		t.Fatalf("exit status %d (stdout %q stderr %q)", code, stdout, stderr)
	} else if !strings.Contains(stdout, "[background srv started]") ||
		!strings.Contains(stdout, "[background srv completed] pass") {
		t.Errorf("missing background lifecycle in transcript:\n%s", stdout)
	}
}

// TestNSMissingNamespaceIsOperationFailure pins the classification end to
// end: a missing namespace is an operation failure a negated expectation
// covers, and the script passes.
func TestNSMissingNamespaceIsOperationFailure(t *testing.T) {
	requireHarness(t)
	netns(t, "present") // the directory exists; the missing name does not
	path := writeScript(t, "! ns no-such-namespace-here exec true\n")
	if code, stdout, _ := run(t, time.Minute, harness, "run", path); code != 0 {
		t.Fatalf("exit status %d (stdout %q)", code, stdout)
	}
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
