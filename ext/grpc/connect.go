package grpc

import (
	"context"
	stderrors "errors"
	"slices"
	"sync"

	"github.com/jhump/protoreflect/v2/grpcreflect"
	"github.com/jhump/protoreflect/v2/protoresolve"
	native "google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/protobuf/reflect/protoregistry"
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

func (c *connection) applicationOptions(options settings, codec *rpcCodec) []native.CallOption {
	calls := append([]native.CallOption{native.ForceCodecV2(codec)}, c.optionsFor(options)...)
	if options.maxRecv != 0 {
		calls = append(calls, native.MaxCallRecvMsgSize(int(options.maxRecv)))
	}
	if options.maxSend != 0 {
		calls = append(calls, native.MaxCallSendMsgSize(int(options.maxSend)))
	}
	return calls
}

func (c *connection) descriptors(ctx context.Context, options settings) *descriptors {
	if c.local != nil {
		return c.local
	}
	ctx, cancel := context.WithCancel(ctx)
	fallback := protoresolve.ResolverFromPool(protoregistry.GlobalFiles)
	reflection := grpcreflect.NewClientAuto(ctx, reflectionConnection{c.client, c.optionsFor(options)}, grpcreflect.WithFallbackResolvers(protoregistry.GlobalFiles, protoregistry.GlobalTypes))
	files := reflection.AsResolver()
	return &descriptors{
		files: files, types: protoresolve.Combine(files, fallback).AsTypeResolver(), services: reflection.ListServices,
		close: func() { cancel(); reflection.Reset() }, reset: reflection.Reset,
	}
}

type reflectionConnection struct {
	*native.ClientConn
	options []native.CallOption
}

func (c reflectionConnection) NewStream(ctx context.Context, desc *native.StreamDesc, method string, opts ...native.CallOption) (native.ClientStream, error) {
	return c.ClientConn.NewStream(ctx, desc, method, append(slices.Clone(c.options), opts...)...)
}
