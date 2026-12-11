//go:build e2e

// Package e2e drives the built testharness CLI end to end, against the real
// system: named network namespaces created with iproute2, process signals,
// and the CLI's exit-status contract. The flake's e2e check builds this suite
// alongside the CLI and runs it as root inside a NixOS VM
// (test/nix); where prerequisites are missing the tests report it: they fail
// in the VM, where the environment is part of the test, and skip elsewhere.
package e2e

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/atlas/errors"
)

const (
	// envStrict marks the VM run: the environment is part of the test, so a
	// missing prerequisite is a failure instead of a skip.
	envStrict = "TESTHARNESS_E2E"
	// envBin overrides the binary under test for local runs.
	envBin = "TESTHARNESS_BIN"
)

var harness string // the testharness binary, resolved in TestMain

func TestMain(m *testing.M) {
	if fromEnv := os.Getenv(envBin); fromEnv != "" {
		harness = fromEnv
	} else if bin, err := exec.LookPath("testharness"); err == nil {
		harness = bin
	}
	os.Exit(m.Run())
}

// strict reports whether the run happens inside the VM.
func strict() bool { return os.Getenv(envStrict) != "" }

// requireHarness skips when the binary under test is unavailable, and fails
// inside the VM where it is part of the environment.
func requireHarness(t *testing.T) {
	t.Helper()
	if harness == "" {
		if strict() {
			t.Fatal("testharness is not on PATH")
		}
		t.Skipf("testharness unavailable: set %s or put it on PATH", envBin)
	}
}

// ip resolves iproute2, failing or skipping like requireHarness.
func ip(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("ip")
	if err != nil {
		if strict() {
			t.Fatalf("iproute2 unavailable: %v", err)
		}
		t.Skipf("iproute2 unavailable: %v", err)
	}
	return path
}

// run executes args with a time bound and returns the exit status and
// streams. A run that outlives the bound is killed and reported with status
// -1.
func run(t *testing.T, bound time.Duration, args ...string) (int, string, string) {
	t.Helper()
	requireHarness(t)
	cmd := exec.Command(args[0], args[1:]...)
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
		if errors.As(err, new(*exec.ExitError)) {
			code = func() int {
				var ee *exec.ExitError
				errors.As(err, &ee)
				return ee.ExitCode()
			}()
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

// start runs args without waiting and returns the process and the single
// channel its exit is reported on. A test that never observes the exit leaves
// the kill to the cleanup; the buffered channel absorbs the result either
// way, so nothing blocks on a send without a receiver.
func start(t *testing.T, args ...string) (*exec.Cmd, <-chan error) {
	t.Helper()
	requireHarness(t)
	cmd := exec.Command(args[0], args[1:]...)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	t.Cleanup(func() {
		select {
		case <-done:
			return // exited and observed by the test
		default:
			cmd.Process.Kill()
		}
	})
	return cmd, done
}

// writeScript writes a script file and returns its path.
func writeScript(t *testing.T, text string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "script.txtar")
	if err := os.WriteFile(path, []byte(text), 0666); err != nil {
		t.Fatal(err)
	}
	return path
}

// await polls until probe succeeds or the bound passes.
func await(t *testing.T, bound time.Duration, probe func() bool) {
	t.Helper()
	deadline := time.Now().Add(bound)
	for time.Now().Before(deadline) {
		if probe() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the condition did not hold in time")
}

// killAndWait stops a process and reports its exit status.
func killAndWait(t *testing.T, cmd *exec.Cmd) int {
	t.Helper()
	_ = cmd.Process.Kill()
	err := cmd.Wait()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return 0
}
