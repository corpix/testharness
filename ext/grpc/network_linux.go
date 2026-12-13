//go:build linux

package grpc

import (
	"runtime"

	"golang.org/x/sys/unix"

	atlasnet "git.tatikoma.dev/corpix/atlas/net"
)

type namespaceHandle = atlasnet.NsHandle

func captureNetwork() (*namespaceNetwork, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	handle, err := atlasnet.GetNs()
	if err != nil {
		return nil, err
	}
	if handle.Equal(atlasnet.RootNs()) {
		return nil, handle.Close()
	}
	return &namespaceNetwork{handle: handle}, nil
}

func closeNamespace(handle *namespaceHandle) error {
	return handle.Close()
}

func duplicateNamespace(handle namespaceHandle) (namespaceHandle, error) {
	fd, err := unix.FcntlInt(uintptr(handle), unix.F_DUPFD_CLOEXEC, 0)
	return namespaceHandle(fd), err
}

func withNamespace(handle namespaceHandle, fn func() error) error {
	return atlasnet.WithNs(handle, fn)
}
