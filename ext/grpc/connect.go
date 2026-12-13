package grpc

import (
	"context"
	stderrors "errors"
	"slices"
	"sync"

	native "google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
)

type connection struct {
	client      *native.ClientConn
	options     settings
	callOptions []native.CallOption
	local       *descriptors
	lifetime    context.Context
	cancel      context.CancelFunc
	network     *namespaceNetwork
	closeOnce   sync.Once
	closeErr    error
}

func (c *connection) close(context.Context) error {
	c.closeOnce.Do(func() {
		c.cancel()
		c.network.stop()
		c.closeErr = stderrors.Join(c.client.Close(), c.network.close())
	})
	return c.closeErr
}

func (c *connection) rpcSettings(f flags) (settings, error) {
	options := c.options
	if f.clearHeaders {
		options.headers = nil
	}
	err := options.applyRPC(f.Options)
	return options, err
}

func (c *connection) rpcContext(parent context.Context, options settings) (context.Context, func()) {
	ctx := metadata.NewOutgoingContext(parent, options.headers)
	var cancel context.CancelFunc
	if options.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, options.timeout)
	} else {
		ctx, cancel = context.WithCancel(ctx)
	}
	stop := context.AfterFunc(c.lifetime, cancel)
	if c.lifetime.Err() != nil {
		cancel()
	}
	return ctx, func() {
		stop()
		cancel()
	}
}

func (c *connection) optionsFor(options settings) []native.CallOption {
	calls := slices.Clone(c.callOptions)
	if options.waitForReady != nil {
		calls = append(calls, native.WaitForReady(*options.waitForReady))
	}
	return calls
}
