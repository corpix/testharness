//go:build e2e

// Package e2e runs the built testharness CLI against real named network
// namespaces created with iproute2. The flake's ns-e2e check builds this suite
// and runs it as root inside a NixOS virtual machine; without namespace
// privileges or iproute2 the tests skip with the reason.
package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

var harness string // the testharness binary, resolved in TestMain

func TestMain(m *testing.M) {
	bin, err := exec.LookPath("testharness")
	if err != nil {
		os.Exit(m.Run()) // the tests skip below
	}
	harness = bin
	os.Exit(m.Run())
}

// setup creates named namespaces with ip netns add and removes them at the
// end, and skips the test when the environment cannot provide them.
func setup(t *testing.T, names ...string) {
	t.Helper()
	ip, err := exec.LookPath("ip")
	if err != nil {
		t.Skipf("iproute2 unavailable: %v", err)
	}
	for _, name := range names {
		out, err := exec.Command(ip, "netns", "add", name).CombinedOutput()
		if err != nil {
			t.Skipf("ip netns add %s failed: %v: %s", name, err, strings.TrimSpace(string(out)))
		}
		name := name
		t.Cleanup(func() {
			_, _, _ = run(time.Minute, "ip", "netns", "del", name)
		})
	}
}

// run executes the host's command with a time bound and returns the exit
// status and streams.
func run(bound time.Duration, args ...string) (int, string, string) {
	cmd := exec.Command(args[0], args[1:]...)
	stdout, stderr := &strings.Builder{}, &strings.Builder{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	if err := cmd.Start(); err != nil {
		return -1, "", err.Error()
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			return -1, "", err.Error()
		}
		return code, stdout.String(), stderr.String()
	case <-time.After(bound):
		cmd.Process.Kill()
		cmd.Wait()
		return -1, stdout.String(), stderr.String()
	}
}

// script writes a script file and returns its path.
func script(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.txtar")
	if err := os.WriteFile(path, []byte(text), 0666); err != nil {
		t.Fatal(err)
	}
	return path
}

// TestRunInNamespace drives the CLI end to end: commands run in the named
// namespace and outside it.
func TestRunInNamespace(t *testing.T) {
	setup(t, "th-e2e-a")
	dir := t.TempDir()
	path := script(t, `# namespace isolation

ns th-e2e-a exec ip link show lo
ns th-e2e-a do
    exec ip link show lo
end
exec ip link show lo
`)
	if code, stdout, stderr := run(time.Minute, harness, "run", "-v", "-C", dir, path); code != 0 {
		t.Fatalf("exit status %d (stdout %q stderr %q)", code, stdout, stderr)
	} else if !strings.Contains(stdout, "> ns th-e2e-a exec ip link show lo") {
		t.Errorf("stdout = %q; want the transcript", stdout)
	}
}

// TestRunNestedNamespaces drives nested transitions through two named
// namespaces.
func TestRunNestedNamespaces(t *testing.T) {
	setup(t, "th-e2e-outer", "th-e2e-inner")
	path := script(t, `ns th-e2e-outer do
    ns th-e2e-inner exec ip link show lo
end
`)
	if code, stdout, stderr := run(time.Minute, harness, "run", path); code != 0 {
		t.Fatalf("exit status %d (stdout %q stderr %q)", code, stdout, stderr)
	} else if !strings.Contains(stdout, "ns th-e2e-inner exec ip link show lo") {
		t.Errorf("stdout = %q; want the nested statement in the transcript", stdout)
	}
}

// TestRunBackgroundServerInNamespace starts a long-running subprocess inside
// the namespace, cancels it, and collects it.
func TestRunBackgroundServerInNamespace(t *testing.T) {
	setup(t, "th-e2e-srv")
	path := script(t, `ns th-e2e-srv exec sleep 30 &srv
cancel srv
? wait srv
`)
	// The child is interrupted by cancellation, and the wait reports how it
	// ended: the subprocess dies on the interrupt signal, which the operation
	// classifies as a failure the ? expectation tolerates.
	if code, stdout, stderr := run(time.Minute, harness, "run", path); code != 0 {
		t.Fatalf("exit status %d (stdout %q stderr %q)", code, stdout, stderr)
	} else if !strings.Contains(stdout, "[background]") {
		t.Errorf("stdout = %q; want the background collection", stdout)
	}
}

// TestRunMissingNamespace pins the failure classification end to end: a
// missing namespace is an operation failure an expectation can cover.
func TestRunMissingNamespace(t *testing.T) {
	path := script(t, "! ns th-e2e-missing exec true\n")
	// The negated expectation covers the enter failure: the script passes and
	// the failure itself stays out of the transcript.
	if code, stdout, stderr := run(time.Minute, harness, "run", path); code != 0 {
		t.Fatalf("exit status %d (stdout %q stderr %q)", code, stdout, stderr)
	} else if strings.Contains(stdout, "no such file or directory") {
		t.Errorf("stdout = %q; want the expected failure to stay silent", stdout)
	}
}

// TestSignalCancellation drives SIGINT through the process boundary in the VM:
// the run ends with 128 plus the signal number.
func TestSignalCancellation(t *testing.T) {
	setup(t, "th-e2e-sig")
	path := script(t, "exec sleep 60\n")
	cmd := exec.Command(harness, "run", path)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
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
	case <-time.After(time.Minute):
		cmd.Process.Kill()
		t.Fatal("the run did not end after SIGINT")
	}
}
