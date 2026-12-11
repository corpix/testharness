// In-package tests for the host's exit-status mapping, which has no exported
// surface: Main computes it from the run outcome and the interrupting signal.
package testharness

import (
	"context"
	"os"
	"syscall"
	"testing"

	"git.tatikoma.dev/corpix/atlas/errors"
)

func TestStatusMapping(t *testing.T) {
	app := &App{}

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
	}
	for _, tc := range tests {
		if got := app.status(tc.err, tc.sig); got != tc.want {
			t.Errorf("%s: status = %d; want %d", tc.name, got, tc.want)
		}
	}
}
