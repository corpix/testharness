package grpc

import (
	"context"
	"io"
	"strings"
	"sync/atomic"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/encoding"
	"google.golang.org/grpc/mem"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testscript"
)

func rpcPath(method protoreflect.MethodDescriptor) string {
	return "/" + string(method.Parent().FullName()) + "/" + string(method.Name())
}

func operationError(ctx context.Context, stage string, err error) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return testscript.OperationFailed(errors.Wrap(err, stage))
}

// Observe trailers on the latest native attempt only. They are evidence that
// the peer responded, not a way to recover the raw grpc-status header.
type (
	trailerObserver struct{}
	trailerKey      struct{}
	attemptKey      struct{}
	trailerEvidence struct{ latest atomic.Pointer[atomic.Bool] }
)

func watchTrailers(ctx context.Context) (context.Context, *trailerEvidence) {
	state := &trailerEvidence{}
	return context.WithValue(ctx, trailerKey{}, state), state
}

func (trailerObserver) TagRPC(ctx context.Context, _ *stats.RPCTagInfo) context.Context {
	if state, ok := ctx.Value(trailerKey{}).(*trailerEvidence); ok {
		trailer := new(atomic.Bool)
		state.latest.Store(trailer)
		return context.WithValue(ctx, attemptKey{}, trailer)
	}
	return ctx
}

func (trailerObserver) HandleRPC(ctx context.Context, event stats.RPCStats) {
	if _, ok := event.(*stats.InTrailer); ok {
		if trailer, ok := ctx.Value(attemptKey{}).(*atomic.Bool); ok {
			trailer.Store(true)
		}
	}
}

func (trailerObserver) TagConn(ctx context.Context, _ *stats.ConnTagInfo) context.Context { return ctx }
func (trailerObserver) HandleConn(context.Context, stats.ConnStats)                       {}

// rpcCodec uses the native protobuf encoder and applies the descriptor
// session while decoding extensions. Keep the decode failure for status
// classification, since grpc-go turns codec errors into gRPC statuses.
type rpcCodec struct {
	descriptors *descriptors
	decodeErr   error // read on the same invocation after Invoke or RecvMsg
}

func (*rpcCodec) Name() string { return "proto" }
func (*rpcCodec) Marshal(msg any) (mem.BufferSlice, error) {
	return encoding.GetCodecV2("proto").Marshal(msg)
}

func (codec *rpcCodec) Unmarshal(data mem.BufferSlice, msg any) error {
	if message, ok := msg.(*dynamicpb.Message); ok {
		options := proto.UnmarshalOptions{Resolver: codec.descriptors.types}
		codec.decodeErr = options.Unmarshal(data.Materialize(), message)
		return codec.decodeErr
	}
	return encoding.GetCodecV2("proto").Unmarshal(data, msg)
}

func rpcResult(ctx context.Context, evidence *trailerEvidence, codec *rpcCodec, err error) (*status.Status, error) {
	if err == nil || err == io.EOF {
		return status.New(codes.OK, ""), nil
	}
	if codec.decodeErr != nil {
		return nil, testscript.OperationFailed(errors.Wrap(codec.decodeErr, "decode response"))
	}
	result, ok := status.FromError(err)
	trailer := evidence.latest.Load()
	onWire := ok && trailer != nil && trailer.Load() && !localStatus(result)
	if ctx.Err() != nil {
		local := status.FromContextError(ctx.Err())
		if !onWire || local.Code() == result.Code() && local.Message() == result.Message() {
			return nil, ctx.Err()
		}
	}
	if !onWire {
		return nil, testscript.OperationFailed(
			errors.Errorf("RPC failed locally or without terminal trailers (%s)", status.Code(err)),
		)
	}
	return result, nil
}

// These native errors have recognizable messages and no separate public
// error type. A trailer can race with a size or cardinality error.
func localStatus(result *status.Status) bool {
	message := result.Message()
	switch result.Code() {
	case codes.ResourceExhausted:
		for _, prefix := range []string{
			"grpc: received message larger than max", "grpc: received message after decompression larger than max",
			"grpc: message after decompression larger than max", "trying to send message larger than max",
		} {
			if strings.HasPrefix(message, prefix) {
				return true
			}
		}
	case codes.Internal:
		return strings.HasPrefix(message, "grpc: failed to unmarshal") ||
			strings.HasPrefix(message, "grpc: failed to marshal") ||
			strings.HasPrefix(message, "cardinality violation:")
	}
	return false
}

func assertStatus(result *status.Status, expected codes.Code) error {
	if result.Code() != expected {
		return testscript.Assertion(errors.Errorf("gRPC status %s, expected %s", result.Code(), expected))
	}
	return nil
}
