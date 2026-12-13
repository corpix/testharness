package grpc

import (
	"context"
	"io"
	"sync"

	"git.tatikoma.dev/corpix/atlas/errors"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/types/dynamicpb"

	"git.tatikoma.dev/corpix/testscript"
)

type stream struct {
	client      grpc.ClientStream
	method      protoreflect.MethodDescriptor
	descriptors *descriptors
	evidence    *trailerEvidence
	codec       *rpcCodec
	ctx         context.Context
	end         func()
	done        chan struct{}
	cleanup     func()

	mu                   sync.Mutex
	reading, writing     bool
	halfClosed, finished bool
	pending              *dynamicpb.Message
	terminal             *streamResult
}

type streamResult struct {
	status            *status.Status
	err               error
	headers, trailers metadata.MD
}

type streamAction uint8

const (
	sendMessage streamAction = iota
	receiveMessage
	closeSending
	finishStream
)

func streamCommands(bound *stream) commands {
	prefix := ""
	if bound == nil {
		prefix = "*STREAM "
	}
	return commands{
		"send": command(
			"send one protobuf message",
			prefix+"[OPTIONS]",
			testscript.Both(streamHandler(bound, sendMessage)),
		),
		"recv": command(
			"receive one protobuf message",
			prefix,
			testscript.Both(streamHandler(bound, receiveMessage)),
		),
		"close-send": command(
			"half-close a gRPC stream",
			prefix,
			testscript.Handlers{Foreground: streamHandler(bound, closeSending)},
		),
		"finish": command(
			"verify a gRPC stream's terminal status",
			prefix+"[OPTIONS]",
			testscript.Handlers{Foreground: streamHandler(bound, finishStream)},
		),
	}
}

func streamHandler(bound *stream, action streamAction) testscript.Handler {
	return func(inv *testscript.Invocation) (testscript.Task, error) {
		s, args, err := resource(inv, bound)
		if err != nil {
			return nil, err
		}
		var flags flags
		var payload []byte
		switch action {
		case sendMessage:
			flags, err = parseFlags(args, sendFlags)
			if err == nil {
				payload, err = flags.payload(inv)
			}
		case finishStream:
			flags, err = parseFlags(args, finishFlags)
		default:
			if len(args) != 0 {
				err = testscript.ErrUsage
			}
		}
		if err != nil {
			return nil, err
		}
		release, err := s.claim(action)
		if err != nil {
			return nil, err
		}
		if inv.Background {
			if err := inv.OnCleanup(func(context.Context) error { release(); return nil }); err != nil {
				release()
				return nil, err
			}
		}
		return func(ctx context.Context) (string, string, error) {
			defer release()
			if ctx.Err() != nil && action != finishStream {
				return "", "", ctx.Err()
			}
			interrupt := context.AfterFunc(ctx, s.end)
			defer interrupt()
			switch action {
			case sendMessage:
				return "", "", s.send(payload)
			case receiveMessage:
				out, err := s.recv()
				return out, "", err
			case closeSending:
				return "", "", s.closeSend()
			case finishStream:
				stderr, err := s.finish(flags)
				return "", stderr, err
			default:
				return "", "", errors.New("unknown stream action")
			}
		}, nil
	}
}

func (s *stream) claim(action streamAction) (func(), error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var busy *bool
	if action == sendMessage || action == closeSending {
		busy = &s.writing
	} else {
		busy = &s.reading
	}
	switch {
	case s.finished:
		return nil, testscript.OperationFailed(errors.New("stream already finished"))
	case *busy:
		return nil, testscript.OperationFailed(errors.New("stream direction already in use"))
	case action == finishStream && (s.writing || !s.halfClosed && s.terminal == nil):
		return nil, testscript.OperationFailed(
			errors.New("finish requires a half-closed sending side or an observed terminal result"),
		)
	case action == sendMessage && (s.halfClosed || s.terminal != nil):
		return nil, testscript.OperationFailed(errors.New("stream sending side is closed"))
	}
	*busy = true
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			*busy = false
			s.mu.Unlock()
		})
	}, nil
}

func (s *stream) send(payload []byte) error {
	if err := s.ctx.Err(); err != nil {
		return err
	}
	message, err := s.descriptors.request(s.ctx, s.method, payload)
	if err != nil {
		return err
	}
	s.descriptors.reset()
	err = s.client.SendMsg(message)
	if !s.method.IsStreamingClient() && err == nil {
		s.mu.Lock()
		s.halfClosed = true
		s.mu.Unlock()
	}
	if err == io.EOF && s.ctx.Err() == nil {
		return testscript.OperationFailed(
			errors.New("stream stopped accepting sends; receive to observe terminal status"),
		)
	}
	return operationError(s.ctx, "send stream message", err)
}

func (s *stream) closeSend() error {
	s.mu.Lock()
	alreadyClosed := s.halfClosed || s.terminal != nil
	s.mu.Unlock()
	if alreadyClosed {
		return nil
	}
	if err := s.ctx.Err(); err != nil {
		return err
	}
	if !s.method.IsStreamingClient() {
		return testscript.OperationFailed(errors.New("send the request before half-closing this stream"))
	}
	// The write direction is reserved, so no SendMsg can run concurrently.
	if err := s.client.CloseSend(); err != nil {
		return operationError(s.ctx, "half-close stream", err)
	}
	s.mu.Lock()
	s.halfClosed = true
	s.mu.Unlock()
	return nil
}

func (s *stream) read() (*dynamicpb.Message, *streamResult) {
	message := dynamicpb.NewMessage(s.method.Output())
	err := s.client.RecvMsg(message)
	if err == nil && s.method.IsStreamingServer() {
		return message, nil
	}
	result, localErr := rpcResult(s.ctx, s.evidence, s.codec, err)
	terminal := &streamResult{status: result, err: localErr}
	if localErr == nil {
		terminal.headers, _ = s.client.Header()
		terminal.trailers = s.client.Trailer()
	}
	if err != nil {
		message = nil
	}
	return message, terminal
}

func (s *stream) recv() (string, error) {
	s.mu.Lock()
	message, terminal := s.pending, s.terminal
	s.pending = nil
	s.mu.Unlock()
	if message == nil && terminal == nil {
		message, terminal = s.read()
		if terminal != nil {
			s.mu.Lock()
			s.terminal = terminal
			s.mu.Unlock()
		}
	}
	if message != nil {
		text, err := s.descriptors.response(message)
		s.descriptors.reset()
		return text, operationError(s.ctx, "encode stream response", err)
	}
	if terminal.err != nil {
		return "", terminal.err
	}
	return "", testscript.Assertion(
		errors.Errorf("no response message; stream reached status %s", terminal.status.Code()),
	)
}

func (s *stream) finish(flags flags) (string, error) {
	s.mu.Lock()
	pending, terminal := s.pending, s.terminal
	s.mu.Unlock()
	if pending != nil {
		return "", testscript.Assertion(errors.New("stream has an unread response; receive it before finishing"))
	}
	if terminal == nil {
		message, result := s.read()
		s.mu.Lock()
		s.pending, s.terminal = message, result
		s.mu.Unlock()
		if message != nil {
			return "", testscript.Assertion(errors.New("stream has an unread response; receive it before finishing"))
		}
		terminal = result
	}
	defer func() {
		s.mu.Lock()
		s.finished = true
		close(s.done)
		s.mu.Unlock()
		s.cleanup()
	}()
	if terminal.err != nil {
		return "", terminal.err
	}
	return diagnostics(flags.show, terminal.headers, terminal.trailers, terminal.status, s.descriptors),
		assertStatus(terminal.status, flags.expect)
}
