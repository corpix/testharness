//go:build linux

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

// TestBinarySignalCancellation pins the process boundary: SIGINT cancels the
// run, the engine interrupts its subprocesses, and the exit status is 128 plus
// the signal number.
func TestBinarySignalCancellation(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "sig.txtar")
	// The child records its pid and replaces itself with sleep, so the test can
	// check that cancellation reached it.
	text := "exec sh -c 'echo $$ > pid; exec sleep 60'\n"
	if err := os.WriteFile(script, []byte(text), 0o666); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "run", "-C", dir, script)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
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
