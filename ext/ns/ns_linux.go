//go:build linux

package ns

import (
	"path/filepath"
	"runtime"

	"github.com/vishvananda/netns"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/atlas/net"
)

// setns is the transition syscall, a seam for fault-injection tests.
var setns = net.SetNs

// enterNamed runs fn on the calling goroutine inside the named namespace below
// dir. The goroutine's thread is locked for the whole call and returned to its
// original namespace when fn returns, on success, failure, cancellation and
// panic alike.
//
// A thread whose original namespace cannot be restored stays locked inside the
// foreign one: the guard reports restoreError and must not run again on that
// goroutine. The runtime retires the thread when the goroutine exits, and no
// other goroutine ever runs on it meanwhile.
func enterNamed(dir, name string, fn func() error) (err error) {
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

	panicking := true
	defer func() {
		if rerr := setns(prev); rerr != nil {
			if !panicking {
				// The body's outcome cannot be reported from a thread that
				// never left the namespace: the restoration failure supersedes
				// it.
				err = restoreError{rerr}
			} else if r := recover(); r != nil {
				// The panic unwinds: carry the restoration failure next to the
				// panic value instead of dropping it.
				panic(errors.Errorf("%v; additionally, the original network namespace could not be restored: %w", r, restoreError{rerr}))
			}
			// No unlock: the thread is contaminated, and UnlockOSThread would
			// return it to the pool for other goroutines.
			return
		}
		runtime.UnlockOSThread()
	}()

	err = fn()
	panicking = false
	return err
}
