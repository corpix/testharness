//go:build e2e && linux

package e2e

import (
	"testing"

	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	matchdata "git.tatikoma.dev/corpix/testharness/test/data/match"
)

// TestMatchScripts runs the shared match fixtures through the packaged
// CLI: the same archives the Go suite runs in process.
func TestMatchScripts(t *testing.T) {
	cfg, dir, env := grpcserver.RPCFixtures(t)
	for _, name := range []string{"composition", "grpc", "jq"} {
		t.Run(name, func(t *testing.T) {
			runScriptFixture(t, matchdata.Files, name+".txtar", cfg, dir, nil, env)
		})
	}
}
