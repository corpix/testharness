package grpc_test

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/tools/txtar"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/resolver"

	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/ext"
	client "git.tatikoma.dev/corpix/testharness/ext/grpc"
	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	grpcdata "git.tatikoma.dev/corpix/testharness/test/data/grpc"
	"git.tatikoma.dev/corpix/testscript"
)

func pointer[T any](value T) *T { return &value }

func fixture(t *testing.T, fixtures fs.FS, name string) *txtar.Archive {
	t.Helper()
	data, err := fs.ReadFile(fixtures, name)
	if err != nil {
		t.Fatal(err)
	}
	return txtar.Parse(data)
}

func appFor(t *testing.T, config client.Config) *testharness.App {
	t.Helper()
	cfg, err := testharness.Defaults[testharness.Config]()
	if err != nil {
		t.Fatal(err)
	}
	cfg.GRPC = config
	app, err := testharness.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return app
}

func execute(t *testing.T, app *testharness.App, archive *txtar.Archive, env ...string) (string, error) {
	t.Helper()
	var log bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	_, err := app.RunScript(
		ctx,
		&testharness.Run{Script: archive, Workdir: t.TempDir(), Environ: append(os.Environ(), env...), Log: &log},
	)
	return log.String(), err
}

func runFixture(t *testing.T, app *testharness.App, archive *txtar.Archive, env ...string) {
	t.Helper()
	log, err := execute(t, app, archive, env...)
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
}

func TestGRPCFixtures(t *testing.T) {
	cfg, dir, env := grpcserver.RPCFixtures(t)
	app := appFor(t, cfg)
	if err := app.Extensions().Override(client.Name, ext.GRPCOptions(client.WithConfigDirectory(dir))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"rpc.txtar", "streams.txtar", "descriptors.txtar"} {
		t.Run(name, func(t *testing.T) {
			runFixture(t, app, fixture(t, grpcdata.Files, name), env...)
		})
	}
}

type observedStream struct {
	grpc.ClientStream
	reading chan<- struct{}
}

func (stream observedStream) RecvMsg(msg any) error {
	select {
	case stream.reading <- struct{}{}:
	default:
	}
	return stream.ClientStream.RecvMsg(msg)
}

func TestStreamCancellationAndTerminalRetention(t *testing.T) {
	server, address := grpcserver.TCP(t, false)
	app := appFor(t, client.Config{Defaults: client.Options{Plaintext: pointer(true), Timeout: pointer("5s")}})
	reading := make(chan struct{}, 1)
	deadlines := make(chan context.Context, 3)
	interceptor := func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		stream, err := streamer(ctx, desc, cc, method, opts...)
		if err == nil && method == "/fixture.Service/Watch" {
			deadlines <- ctx
			return observedStream{stream, reading}, nil
		}
		return stream, err
	}
	if err := app.Extensions().
		Override(client.Name, ext.GRPCOptions(client.WithDialOptions(grpc.WithStreamInterceptor(interceptor)))); err != nil {
		t.Fatal(err)
	}
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	for name, channel := range map[string]<-chan struct{}{"entered": server.Started, "stopped": server.Stopped, "reading": reading} {
		if err := engine.Register(
			name,
			testscript.Command(
				testscript.CmdUsage{},
				testscript.Handlers{Foreground: testscript.Inline(func(inv *testscript.Invocation) error {
					select {
					case <-channel:
						return nil
					case <-inv.Context().Done():
						return inv.Context().Err()
					}
				})},
			),
		); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.Register(
		"deadline",
		testscript.Command(
			testscript.CmdUsage{},
			testscript.Handlers{Foreground: testscript.Inline(func(inv *testscript.Invocation) error {
				// The first two contexts belong to canceled resources.
				<-deadlines
				<-deadlines
				deadline := <-deadlines
				select {
				case <-deadline.Done():
					return nil
				case <-inv.Context().Done():
					return inv.Context().Err()
				}
			})},
		),
	); err != nil {
		t.Fatal(err)
	}
	runFixture(t, app, fixture(t, os.DirFS("../../test/data/grpc/api"), "cancel.txtar"), "TARGET="+address)
}

func TestTransport(t *testing.T) {
	files, env := grpcserver.TransportFixtures(t)
	archive := fixture(t, grpcdata.Files, "transport.txtar")
	archive.Files = append(archive.Files, files...)
	app := appFor(t, client.Config{Defaults: client.Options{Timeout: pointer("3s")}})
	runFixture(t, app, archive, env...)
}

func TestCancelScopedStreamAcquisition(t *testing.T) {
	_, address := grpcserver.TCP(t, false)
	app := appFor(t, client.Config{Defaults: client.Options{Plaintext: pointer(true)}})
	entered := make(chan struct{})
	interceptor := func(ctx context.Context, desc *grpc.StreamDesc, cc *grpc.ClientConn, method string, streamer grpc.Streamer, opts ...grpc.CallOption) (grpc.ClientStream, error) {
		if method == "/fixture.Service/Watch" {
			close(entered)
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return streamer(ctx, desc, cc, method, opts...)
	}
	if err := app.Extensions().
		Override(client.Name, ext.GRPCOptions(client.WithDialOptions(grpc.WithStreamInterceptor(interceptor)))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	work := t.TempDir()
	done := make(chan error, 1)
	go func() {
		_, err := app.RunScript(ctx, &testharness.Run{Workdir: work, Script: txtar.Parse([]byte(
			"with grpc connect " + address + " do\nwith stream fixture.Service/Watch --wait-for-ready do\nend\nend\n",
		))})
		done <- err
	}()
	select {
	case <-entered:
	case err := <-done:
		t.Fatalf("acquisition failed before barrier: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("acquisition did not reach barrier")
	}
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("acquisition returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("canceled scoped acquisition did not return")
	}
}

type testCredentials struct{}

func (testCredentials) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	return map[string]string{"authorization": "Bearer local-token"}, nil
}

func (testCredentials) RequireTransportSecurity() bool { return false }

type fixedResolver struct{ address string }

func (fixedResolver) Scheme() string { return "fixture" }

func (r fixedResolver) Build(
	_ resolver.Target,
	cc resolver.ClientConn,
	_ resolver.BuildOptions,
) (resolver.Resolver, error) {
	if err := cc.UpdateState(resolver.State{Addresses: []resolver.Address{{Addr: r.address}}}); err != nil {
		return nil, err
	}
	return r, nil
}

func (fixedResolver) ResolveNow(resolver.ResolveNowOptions) {}
func (fixedResolver) Close()                                {}

func TestProgrammaticOptions(t *testing.T) {
	_, address := grpcserver.TCP(t, false)
	app := appFor(t, client.Config{})
	var dialed atomic.Bool
	dialer := func(ctx context.Context, address string) (net.Conn, error) {
		dialed.Store(true)
		return (&net.Dialer{}).DialContext(ctx, "tcp", address)
	}
	if err := app.Extensions().Override(client.Name, ext.GRPCOptions(
		client.WithResolvers(fixedResolver{address}),
		client.WithTransportCredentials(insecure.NewCredentials()),
		client.WithPerRPCCredentials(testCredentials{}),
		client.WithCallOptions(grpc.WaitForReady(true)),
		client.WithDialOptions(grpc.WithContextDialer(dialer)),
	)); err != nil {
		t.Fatal(err)
	}
	runFixture(t, app, txtar.Parse([]byte(`
with grpc connect fixture:///embedded do
    call fixture.Service/Auth --timeout 5s
    stdout '"ready":true'
end
`)))
	if !dialed.Load() {
		t.Fatal("configured dialer was not used")
	}
}
