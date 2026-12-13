// Package grpc installs a dynamic gRPC client in the testharness toolbox.
package grpc

import (
	"path/filepath"
	"slices"

	native "google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/resolver"

	"git.tatikoma.dev/corpix/atlas/errors"
)

// Option configures an [Extension].
type Option func(*Extension) error

// WithConfigDirectory sets the base for paths originating in configuration.
func WithConfigDirectory(dir string) Option {
	return func(e *Extension) error {
		abs, err := filepath.Abs(dir)
		if err != nil {
			return err
		}
		e.dir = abs
		return nil
	}
}

// WithDialOptions adds native channel options. Use the typed options below
// for credentials and resolvers. The isolated path controls socket creation.
func WithDialOptions(options ...native.DialOption) Option {
	options = slices.Clone(options)
	return func(e *Extension) error {
		e.dialOptions = append(slices.Clone(e.dialOptions), options...)
		return nil
	}
}

// WithCallOptions adds native options to application and reflection RPCs.
func WithCallOptions(options ...native.CallOption) Option {
	options = slices.Clone(options)
	return func(e *Extension) error {
		e.callOptions = append(slices.Clone(e.callOptions), options...)
		return nil
	}
}

// WithTransportCredentials selects credentials for connections using the
// default transport security settings.
func WithTransportCredentials(creds credentials.TransportCredentials) Option {
	return func(e *Extension) error {
		if creds == nil {
			return errors.New("grpc: nil transport credentials")
		}
		e.transport = creds.Clone()
		return nil
	}
}

// WithPerRPCCredentials supplies native credentials to every RPC.
func WithPerRPCCredentials(creds credentials.PerRPCCredentials) Option {
	return func(e *Extension) error {
		if creds == nil {
			return errors.New("grpc: nil per-RPC credentials")
		}
		e.perRPC = creds
		return nil
	}
}

// WithResolvers supplies channel-local builders. In an isolated namespace,
// additional schemes must resolve without opening sockets outside that namespace.
func WithResolvers(builders ...resolver.Builder) Option {
	builders = slices.Clone(builders)
	return func(e *Extension) error {
		for _, builder := range builders {
			if builder == nil || builder.Scheme() == "" {
				return errors.New("grpc: invalid resolver builder")
			}
		}
		e.resolvers = append(slices.Clone(e.resolvers), builders...)
		return nil
	}
}
