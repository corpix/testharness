//go:build e2e

// Package e2e drives the built testharness CLI end to end, against the real
// system: named network namespaces created with iproute2, process signals,
// and the CLI's exit-status contract. The flake's e2e check builds this suite
// alongside the CLI and runs it as root inside a NixOS VM
// (test/nix); where prerequisites are missing the tests report it: they fail
// in the VM, where the environment is part of the test, and skip elsewhere.
package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const (
	// envMode selects how the suite treats its environment: strict is the
	// VM run — the environment is part of the test, so a missing
	// prerequisite fails — and sandbox is a local run, where it skips.
	// Unset means sandbox.
	envMode = "TESTHARNESS_MODE"
	modeStrict  = "strict"
	modeSandbox = "sandbox"
)

var harness string // the testharness binary, resolved in TestMain

func TestMain(m *testing.M) {
	switch mode := os.Getenv(envMode); mode {
	case "", modeSandbox:
	case modeStrict:
	default:
		fmt.Fprintf(os.Stderr, "testharness-e2e: unknown %s=%q; want %q or %q\n",
			envMode, mode, modeStrict, modeSandbox)
		os.Exit(2)
	}
	if bin, err := exec.LookPath("testharness"); err == nil {
		harness = bin
	}
	os.Exit(m.Run())
}

// strict reports whether the run happens inside the VM.
func strict() bool { return os.Getenv(envMode) == modeStrict }

// requireHarness skips when the binary under test is unavailable, and fails
// inside the VM where it is part of the environment.
func requireHarness(t *testing.T) {
	t.Helper()
	if harness == "" {
		if strict() {
			t.Fatal("testharness is not on PATH")
		}
		t.Skipf("testharness unavailable: put it on PATH")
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
