//go:build !linux

package grpc

import "git.tatikoma.dev/corpix/atlas/errors"

type namespaceHandle int

var errNamespaceUnsupported = errors.New("network namespaces require Linux")

func captureNetwork() (*namespaceNetwork, error) { return nil, nil }

func closeNamespace(*namespaceHandle) error { return errNamespaceUnsupported }

func duplicateNamespace(namespaceHandle) (namespaceHandle, error) {
	return -1, errNamespaceUnsupported
}

func withNamespace(namespaceHandle, func() error) error { return errNamespaceUnsupported }
