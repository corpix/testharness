//go:build !linux

package ns

import "git.tatikoma.dev/corpix/atlas/errors"

// defaultEnter never enters: network namespaces are a Linux feature, and the
// ns command reports the mismatch as an operation failure so scripts stay
// portable under [GOOS:linux] guards.
func defaultEnter(dir, name string, fn func() error) error {
	return errors.New("network namespaces are a Linux feature")
}
