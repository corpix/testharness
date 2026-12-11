//go:build !linux

// Package testns is the non-Linux stub: there are no network namespaces to
// enter, so the suite runs directly and namespace tests skip.
package namespace

import (
	"os"
	"testing"
)

// Main runs m directly.
func Main(m *testing.M) {
	os.Exit(m.Run())
}

// Available reports whether network namespaces are enterable: they are not.
var Available = false

// Require skips the test on every platform without network namespaces.
func Require(t testing.TB) {
	t.Helper()
	t.Skip("network namespaces are a Linux feature")
}
