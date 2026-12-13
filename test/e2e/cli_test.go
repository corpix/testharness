//go:build e2e && linux

package e2e

import (
	"testing"

	"git.tatikoma.dev/corpix/testharness/internal/test"
	e2edata "git.tatikoma.dev/corpix/testharness/test/data/e2e"
)

func TestCLISmoke(t *testing.T) {
	test.RunCLIDriver(t, e2edata.Files, "cli/run.txtar", harness)
}
