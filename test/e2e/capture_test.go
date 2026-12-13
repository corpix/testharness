//go:build e2e && linux

package e2e

import (
	"testing"

	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	capturedata "git.tatikoma.dev/corpix/testharness/test/data/capture"
)

// TestCaptureScripts runs the shared capture fixtures through the packaged
// CLI: the same archives the Go suite runs in process.
func TestCaptureScripts(t *testing.T) {
	cfg, dir, env := grpcserver.RPCFixtures(t)
	for _, name := range []string{"composition", "grpc"} {
		t.Run(name, func(t *testing.T) {
			runScriptFixture(t, capturedata.Files, name+".txtar", cfg, dir, nil, env)
		})
	}
}
