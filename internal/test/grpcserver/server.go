// Package grpcserver provides a local dynamic service for harness fixtures.
package grpcserver

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"github.com/bufbuild/protocompile"
	"github.com/bufbuild/protocompile/wellknownimports"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/reflection"
	reflectv1 "google.golang.org/grpc/reflection/grpc_reflection_v1"
	reflectalpha "google.golang.org/grpc/reflection/grpc_reflection_v1alpha"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const Proto = `syntax = "proto3";
package fixture;
import "google/protobuf/timestamp.proto";
import "google/protobuf/any.proto";
message Message {
  string value = 1;
  bool ready = 2;
  google.protobuf.Timestamp time = 3;
  google.protobuf.Any detail = 4;
}
service Service {
  rpc Get(Message) returns (Message);
  rpc Auth(Message) returns (Message);
  rpc Reject(Message) returns (Message);
  rpc Large(Message) returns (Message);
  rpc Watch(Message) returns (stream Message);
  rpc Upload(stream Message) returns (Message);
  rpc Exchange(stream Message) returns (stream Message);
}
`

// Server implements all four RPC shapes and can signal test barriers.
type Server struct {
	GRPC    *grpc.Server
	File    protoreflect.FileDescriptor
	Started chan struct{}
	Stopped chan struct{}
}

// New registers a service without generated client or service code. Pass
// alphaOnly to publish only the v1alpha reflection service.
func New(t testing.TB, alphaOnly bool, opts ...grpc.ServerOption) *Server {
	t.Helper()
	compiler := protocompile.Compiler{Resolver: wellknownimports.WithStandardImports(&protocompile.SourceResolver{
		Accessor: protocompile.SourceAccessorFromMap(map[string]string{"fixture.proto": Proto}),
	})}
	files, err := compiler.Compile(t.Context(), "fixture.proto")
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{
		GRPC:    grpc.NewServer(opts...),
		File:    files[0],
		Started: make(chan struct{}, 10),
		Stopped: make(chan struct{}, 10),
	}
	desc := &grpc.ServiceDesc{
		ServiceName: "fixture.Service",
		HandlerType: (*interface{})(nil),
		Metadata:    "fixture.proto",
	}
	for i := 0; i < s.File.Services().Get(0).Methods().Len(); i++ {
		method := s.File.Services().Get(0).Methods().Get(i)
		name := string(method.Name())
		if method.IsStreamingClient() || method.IsStreamingServer() {
			desc.Streams = append(desc.Streams, grpc.StreamDesc{
				StreamName: name, ClientStreams: method.IsStreamingClient(),
				ServerStreams: method.IsStreamingServer(), Handler: func(_ any, stream grpc.ServerStream) error {
					return s.stream(name, stream)
				},
			})
		} else {
			desc.Methods = append(
				desc.Methods,
				grpc.MethodDesc{
					MethodName: name,
					Handler: func(_ any, ctx context.Context, decode func(any) error, intercept grpc.UnaryServerInterceptor) (any, error) {
						request := s.message()
						if err := decode(request); err != nil {
							return nil, err
						}
						handle := func(ctx context.Context, request any) (any, error) {
							return s.unary(name, ctx, request.(*dynamicpb.Message))
						}
						if intercept == nil {
							return handle(ctx, request)
						}
						return intercept(
							ctx,
							request,
							&grpc.UnaryServerInfo{Server: s, FullMethod: "/fixture.Service/" + name},
							handle,
						)
					},
				},
			)
		}
	}
	s.GRPC.RegisterService(desc, s)
	reflectionOptions := reflection.ServerOptions{Services: s.GRPC, DescriptorResolver: files.AsResolver()}
	reflectalpha.RegisterServerReflectionServer(s.GRPC, reflection.NewServer(reflectionOptions))
	if !alphaOnly {
		reflectv1.RegisterServerReflectionServer(s.GRPC, reflection.NewServerV1(reflectionOptions))
	}
	t.Cleanup(s.GRPC.Stop)
	return s
}

func (s *Server) Serve(t testing.TB, listener net.Listener) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- s.GRPC.Serve(listener) }()
	t.Cleanup(func() {
		s.GRPC.Stop()
		if err := <-done; err != nil && !errors.Is(err, grpc.ErrServerStopped) && !errors.Is(err, net.ErrClosed) {
			t.Error(err)
		}
	})
}

func (s *Server) message() *dynamicpb.Message {
	return dynamicpb.NewMessage(s.File.Messages().ByName("Message"))
}

func field(msg *dynamicpb.Message, name protoreflect.Name) protoreflect.FieldDescriptor {
	return msg.Descriptor().Fields().ByName(name)
}

func (s *Server) reply(value string) *dynamicpb.Message {
	msg := s.message()
	msg.Set(field(msg, "value"), protoreflect.ValueOfString(value))
	return msg
}

func (s *Server) unary(name string, ctx context.Context, msg *dynamicpb.Message) (any, error) {
	switch name {
	case "Auth":
		values := metadata.ValueFromIncomingContext(ctx, "authorization")
		if len(values) != 1 || values[0] != "Bearer local-token" {
			return nil, status.Error(codes.Unauthenticated, "credential required")
		}
	case "Reject":
		_ = grpc.SendHeader(ctx, metadata.Pairs("x-fixture", "header"))
		_ = grpc.SetTrailer(ctx, metadata.Pairs("x-fixture", "trailer", "sample-bin", "\x00\x01"))
		rejected, _ := status.New(codes.NotFound, "fixture missing").WithDetails(wrapperspb.String("fixture detail"))
		return nil, rejected.Err()
	case "Large":
		return s.reply(strings.Repeat("x", 256)), nil
	}
	msg.Set(field(msg, "ready"), protoreflect.ValueOfBool(true))
	return msg, nil
}

func (s *Server) stream(name string, stream grpc.ServerStream) error {
	var values []string
	for {
		msg := s.message()
		err := stream.RecvMsg(msg)
		if err == io.EOF {
			if name == "Upload" {
				return stream.SendMsg(s.reply(strings.Join(values, "+")))
			}
			return nil
		}
		if err != nil {
			return err
		}
		value := msg.Get(field(msg, "value")).String()
		switch name {
		case "Watch":
			switch value {
			case "pending":
				s.Started <- struct{}{}
				<-stream.Context().Done()
				s.Stopped <- struct{}{}
				return stream.Context().Err()
			case "reject":
				return status.Error(codes.PermissionDenied, "fixture refused")
			}
			if err := stream.SendMsg(s.reply("created")); err != nil {
				return err
			}
			return stream.SendMsg(s.reply("updated"))
		case "Upload":
			values = append(values, value)
		case "Exchange":
			if err := stream.SendMsg(s.reply(value)); err != nil {
				return err
			}
		}
	}
}
