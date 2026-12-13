// In-package tests for the host's exit-status mapping, which has no exported
// surface: Main computes it from the run outcome and the interrupting signal.
package cli

import (
	"context"
	"os"
	"os/exec"
	"syscall"
	"testing"

	urfave "github.com/urfave/cli/v3"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
)

func TestStatusMapping(t *testing.T) {
	scriptFailure := &testharness.CommandError{Op: "exec", Err: &exec.ExitError{}}

	tests := []struct {
		name string
		err  error
		sig  os.Signal
		want int
	}{
		{"pass", nil, nil, StatusPass},
		{"failure", errors.New("boom"), nil, StatusFailure},
		{"usage", Exit(errors.New("bad"), StatusUsage), nil, StatusUsage},
		{"interrupt", context.Canceled, syscall.SIGINT, 130},
		{"terminated", context.Canceled, syscall.SIGTERM, 143},
		{"interrupted failure", errors.New("boom"), syscall.SIGINT, 130},
		{"interrupted cooperative return", nil, syscall.SIGINT, 130},
		{"script failure with child exit", scriptFailure, nil, StatusFailure},
		{"subprocess exit error", &exec.ExitError{}, nil, StatusFailure},
		{"framework exit coder", urfave.Exit("help topic", 3), nil, StatusFailure},
	}
	for _, tc := range tests {
		if got := exitStatus(tc.err, tc.sig); got != tc.want {
			t.Errorf("%s: status = %d; want %d", tc.name, got, tc.want)
		}
	}
}
