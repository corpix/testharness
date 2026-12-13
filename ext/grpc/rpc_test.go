package grpc

import (
	"context"
	"errors"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/stats"
	"google.golang.org/grpc/status"
)

func TestObservedRPCStatusSurvivesLocalCancellation(t *testing.T) {
	parent, cancel := context.WithCancel(t.Context())
	ctx, evidence := watchTrailers(parent)
	observer := trailerObserver{}
	attempt := observer.TagRPC(ctx, &stats.RPCTagInfo{})
	cancel()
	remote := status.Error(codes.PermissionDenied, "rejected")
	if _, err := rpcResult(ctx, evidence, &rpcCodec{}, remote); !errors.Is(err, context.Canceled) {
		t.Fatalf("without trailers: %v", err)
	}
	observer.HandleRPC(attempt, &stats.InTrailer{Client: true})
	got, err := rpcResult(ctx, evidence, &rpcCodec{}, remote)
	if err != nil || got.Code() != codes.PermissionDenied {
		t.Fatalf("observed remote status: %v, %v", got, err)
	}
	if _, err := rpcResult(
		ctx,
		evidence,
		&rpcCodec{},
		status.FromContextError(ctx.Err()).Err(),
	); !errors.Is(
		err,
		context.Canceled,
	) {
		t.Fatalf("local cancellation with trailers: %v", err)
	}
}
