//go:build linux

package ns

import (
	"path/filepath"

	"github.com/vishvananda/netns"

	"git.tatikoma.dev/corpix/atlas/net"
)

// defaultEnter enters the named namespace below dir through atlas/net: the
// namespace handle is resolved from its path, and WithNs runs fn on a
// dedicated goroutine whose thread is locked for the whole transition and
// restored to its original namespace afterwards — on success, failure,
// cancellation and panic alike.
//
// A failed restoration does not unwind: atlas/net leaves the thread locked in
// the foreign namespace so the runtime retires it, and reports the failure to
// the caller.
func defaultEnter(dir, name string, fn func() error) error {
	target, err := netns.GetFromPath(filepath.Join(dir, name))
	if err != nil {
		return err
	}
	defer net.CloseNs(target)
	return net.WithNs(target, fn)
}
