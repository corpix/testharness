//go:build e2e && linux

package e2e

import (
	"testing"

	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	iterdata "git.tatikoma.dev/corpix/testharness/test/data/iter"
)

// TestIterScripts runs the shared iter fixtures through the packaged CLI:
// the same archives the Go suite runs in process.
func TestIterScripts(t *testing.T) {
	cfg, dir, env := grpcserver.RPCFixtures(t)
	for _, name := range []string{"composition", "grpc"} {
		t.Run(name, func(t *testing.T) {
			runScriptFixture(t, iterdata.Files, name+".txtar", cfg, dir, nil, env)
		})
	}
}
