//go:build e2e && linux

package e2e

import (
	"context"
	"os/exec"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/testharness/internal/test"
	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	jqdata "git.tatikoma.dev/corpix/testharness/test/data/jq"
)

// TestJQScripts runs the shared jq fixtures through the packaged CLI: the
// same archives the Go suite runs in process.
func TestJQScripts(t *testing.T) {
	cfg, dir, env := grpcserver.RPCFixtures(t)
	for _, name := range []string{"basic", "inputs", "vars", "errors", "background", "grpc"} {
		t.Run(name, func(t *testing.T) {
			runScriptFixture(t, jqdata.Files, name+".txtar", cfg, dir, nil, env)
		})
	}
}

// TestJQNetworking exercises the Linux networking example on real interfaces:
// the packaged CLI parses ip's JSON and asserts on it.
func TestJQNetworking(t *testing.T) {
	script := test.WriteScript(t, "exec ip -j addr show\njq -e 'any(.[]; .ifname == \"lo\")'\nstdout '^true$'\n")
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, harness, "run", "-v", script)
	cmd.Dir = t.TempDir()
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}
