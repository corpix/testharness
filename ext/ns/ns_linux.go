//go:build linux

package ns

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/vishvananda/netns"

	"git.tatikoma.dev/corpix/atlas/net"
)

// setns is the transition syscall, a seam for fault-injection tests.
var setns = net.SetNs

// enterNamed runs fn on the calling goroutine inside the named namespace below
// dir. The goroutine's thread is locked for the whole call and returned to its
// original namespace when fn returns, on success, failure, cancellation and
// panic alike.
//
// Restoration failure must not unwind: even deferred scope cleanup could
// touch services inside the wrong namespace.
func enterNamed(dir, name string, fn func() error) error {
	target, err := netns.GetFromPath(filepath.Join(dir, name))
	if err != nil {
		return enterError{err}
	}
	defer net.CloseNs(target)

	runtime.LockOSThread()
	var prev net.NsHandle
	prev, err = net.GetNs()
	if err != nil {
		runtime.UnlockOSThread()
		return enterError{err}
	}
	defer net.CloseNs(prev)

	if err := setns(target); err != nil {
		runtime.UnlockOSThread()
		return enterError{err}
	}

	defer func() {
		if rerr := setns(prev); rerr != nil {
			fmt.Fprintf(os.Stderr, "testharness: fatal: failed to restore the previous network namespace after %q: %v\n", name, rerr)
			os.Exit(1)
		}
		runtime.UnlockOSThread()
	}()

	return fn()
}
