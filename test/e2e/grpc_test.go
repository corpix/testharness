//go:build e2e && linux

package e2e

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	e2edata "git.tatikoma.dev/corpix/testharness/test/data/e2e"
)

func TestGRPCNamespaceReconnect(t *testing.T) {
	name, _ := netns(t, "grpc")
	servers := grpcserver.InNamespace(t, filepath.Join("/run/netns", name))
	origin, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	source, err := e2edata.Files.ReadFile("grpc-namespace.txtar")
	if err != nil {
		t.Fatal(err)
	}
	script := writeScript(t, string(source))
	gate := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, harness, "run", script)
	cmd.Env = append(os.Environ(), "NS="+name, "ABSTRACT="+servers.Abstract, "TARGET="+servers.Target, "ORIGIN="+origin, "GATE="+gate)
	type completion struct {
		output []byte
		err    error
	}
	done := make(chan completion, 1)
	go func() {
		output, err := cmd.CombinedOutput()
		done <- completion{output, err}
	}()
	for {
		if _, err := os.Stat(filepath.Join(gate, "rotate")); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case result := <-done:
			t.Fatalf("script exited before reconnect barrier: %v\n%s", result.err, result.output)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	servers.Rotate(t)
	if err := os.WriteFile(filepath.Join(gate, "ready"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	result := <-done
	if result.err != nil {
		t.Fatalf("%v\n%s", result.err, result.output)
	}
}
