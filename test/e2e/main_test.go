//go:build e2e

// Package e2e drives the built testharness CLI end to end, against the real
// system: named network namespaces created with iproute2, process signals,
// and the CLI's exit-status contract. The NixOS VM (test/nix) is the target
// environment and the only place the suite runs: the binary under test is
// passed in with -testharness, and a missing prerequisite fails the run.
package e2e

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

var harness string // the binary under test, passed by the VM test script

func TestMain(m *testing.M) {
	bin := flag.String("testharness", "", "path to the testharness binary under test")
	flag.Parse()
	if *bin == "" {
		fmt.Fprintln(os.Stderr, "testharness-e2e: -testharness is required: pass the binary under test")
		os.Exit(2)
	}
	harness = *bin
	os.Exit(m.Run())
}

// ip resolves iproute2, part of the VM environment.
func ip(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("ip")
	if err != nil {
		t.Fatalf("iproute2 unavailable: %v", err)
	}
	return path
}

// start runs args without waiting and returns the process and the single
// channel its exit is reported on. A test that never observes the exit leaves
// the kill to the cleanup; the buffered channel absorbs the result either
// way, so nothing blocks on a send without a receiver.
func start(t *testing.T, args ...string) (*exec.Cmd, <-chan error) {
	t.Helper()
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
