//go:build !linux

package grpc

import (
	native "google.golang.org/grpc"
	"google.golang.org/grpc/resolver"
)

type namespaceNetwork struct{}

func captureNetwork() (*namespaceNetwork, error) { return nil, nil }
func (*namespaceNetwork) stop()                  {}
func (*namespaceNetwork) close() error           { return nil }

func (*namespaceNetwork) validateTarget(string, []resolver.Builder) error { return nil }

func (*namespaceNetwork) builders(builders []resolver.Builder) []resolver.Builder { return builders }

func (*namespaceNetwork) socketDialer(options []native.DialOption) []native.DialOption {
	return options
}
