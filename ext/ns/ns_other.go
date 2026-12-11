//go:build !linux

package ns

import "errors"

// enterNamed never runs: network namespaces are a Linux feature, and the ns
// command reports the mismatch as a command failure so scripts stay portable
// under [GOOS:linux] guards.
func enterNamed(dir, name string, fn func() error) error {
	return enterError{errors.New("network namespaces are a Linux feature")}
}
