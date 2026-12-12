package grpc_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"io/fs"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/ext"
	client "git.tatikoma.dev/corpix/testharness/ext/grpc"
	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	grpcdata "git.tatikoma.dev/corpix/testharness/test/data/grpc"
	"git.tatikoma.dev/corpix/testscript"
	"golang.org/x/tools/txtar"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/resolver"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"
)

func pointer[T any](value T) *T { return &value }

func listen(t testing.TB, network, address string) net.Listener {
	t.Helper()
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

func tcpServer(t testing.TB, alpha bool, opts ...grpc.ServerOption) (*grpcserver.Server, string) {
	t.Helper()
	server := grpcserver.New(t, alpha, opts...)
	listener := listen(t, "tcp4", "127.0.0.1:0")
	server.Serve(t, listener)
	return server, listener.Addr().String()
}

func fixture(t *testing.T, name string) *txtar.Archive {
	t.Helper()
	data, err := fs.ReadFile(grpcdata.Files, name)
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
	_, err := app.RunScript(ctx, &testharness.Run{Script: archive, Workdir: t.TempDir(), Environ: append(os.Environ(), env...), Log: &log})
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
	server, address := tcpServer(t, false)
	_, alpha := tcpServer(t, true)
	dir := t.TempDir()
	data, err := proto.Marshal(&descriptorpb.FileDescriptorSet{File: []*descriptorpb.FileDescriptorProto{protodesc.ToFileDescriptorProto(server.File)}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixture.pb"), data, 0600); err != nil {
		t.Fatal(err)
	}
	addressEndpoint := client.Endpoint{Options: client.Options{Plaintext: pointer(true)}}
	app := appFor(t, client.Config{
		Defaults: client.Options{Timeout: pointer("5s"), Headers: pointer(map[string][]string{"authorization": {"invalid inherited token"}})},
		Endpoints: map[string]client.Endpoint{
			address:   addressEndpoint,
			"main":    {Target: &address, Options: addressEndpoint.Options},
			"alpha":   {Target: &alpha, Options: addressEndpoint.Options},
			"limited": {Target: &address, Options: client.Options{Plaintext: pointer(true), MaxSend: pointer(int32(8)), MaxRecv: pointer(int32(16)), Protoset: pointer("fixture.pb")}},
			"local":   {Target: &address, Options: client.Options{Plaintext: pointer(true), Protoset: pointer("fixture.pb")}},
		},
	})
	if err := app.Extensions().Override(client.Name, ext.GRPCOptions(client.WithConfigDirectory(dir))); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"rpc.txtar", "streams.txtar", "descriptors.txtar"} {
		t.Run(name, func(t *testing.T) {
			runFixture(t, app, fixture(t, name), "TCP="+address, "TOKEN=local-token")
		})
	}
	runFixture(t, app, txtar.Parse([]byte("with grpc connect "+address+" do\ncall fixture.Service/Get\nstdout 'ready'\nend\n")))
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
	server, address := tcpServer(t, false)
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
	if err := app.Extensions().Override(client.Name, ext.GRPCOptions(client.WithDialOptions(grpc.WithStreamInterceptor(interceptor)))); err != nil {
		t.Fatal(err)
	}
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	for name, channel := range map[string]<-chan struct{}{"entered": server.Started, "stopped": server.Stopped, "reading": reading} {
		if err := engine.Register(name, testscript.Command(testscript.CmdUsage{}, testscript.Handlers{Foreground: testscript.Inline(func(inv *testscript.Invocation) error {
			select {
			case <-channel:
				return nil
			case <-inv.Context().Done():
				return inv.Context().Err()
			}
		})})); err != nil {
			t.Fatal(err)
		}
	}
	if err := engine.Register("deadline", testscript.Command(testscript.CmdUsage{}, testscript.Handlers{Foreground: testscript.Inline(func(inv *testscript.Invocation) error {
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
	})})); err != nil {
		t.Fatal(err)
	}
	runFixture(t, app, fixture(t, "cancel.txtar"), "TARGET="+address)
}

func TestTransport(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix sockets in this fixture require a Unix platform")
	}
	ca, key, caPEM := makeCA(t)
	serverTLS, _, _ := makeLeaf(t, ca, key, false)
	_, clientPEM, clientKey := makeLeaf(t, ca, key, true)
	_, tlsAddress := tcpServer(t, false, grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{serverTLS}})))
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	_, mutualAddress := tcpServer(t, false, grpc.Creds(credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{serverTLS}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert,
	})))
	server := grpcserver.New(t, false)
	unixPath := filepath.Join(t.TempDir(), "socket")
	server.Serve(t, listen(t, "unix", unixPath))
	var abstract string
	if runtime.GOOS == "linux" {
		listener := listen(t, "unix", "@"+strings.ReplaceAll(t.Name(), "/", "-")+"-"+big.NewInt(time.Now().UnixNano()).String())
		server.Serve(t, listener)
		abstract = "unix-abstract:" + strings.TrimPrefix(listener.Addr().String(), "@")
	}
	archive := fixture(t, "transport.txtar")
	archive.Files = append(archive.Files, txtar.File{Name: "ca.pem", Data: caPEM},
		txtar.File{Name: "client.pem", Data: clientPEM}, txtar.File{Name: "client.key", Data: clientKey})
	app := appFor(t, client.Config{Defaults: client.Options{Timeout: pointer("3s")}})
	runFixture(t, app, archive, "UNIX=unix://"+unixPath, "ABSTRACT="+abstract, "TLS="+tlsAddress, "MTLS="+mutualAddress)
}

func makeCA(t *testing.T) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageCertSign, IsCA: true, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return ca, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func makeLeaf(t *testing.T, ca *x509.Certificate, signer *ecdsa.PrivateKey, isClient bool) (tls.Certificate, []byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, DNSNames: []string{"fixture.local"},
	}
	if isClient {
		template.SerialNumber = big.NewInt(3)
		template.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, ca, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: keyDER})
	cert, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return cert, certPEM, keyPEM
}

func TestCancelScopedStreamAcquisition(t *testing.T) {
	_, address := tcpServer(t, false)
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
	if err := app.Extensions().Override(client.Name, ext.GRPCOptions(client.WithDialOptions(grpc.WithStreamInterceptor(interceptor)))); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	work := t.TempDir()
	done := make(chan error, 1)
	go func() {
		_, err := app.RunScript(ctx, &testharness.Run{Workdir: work, Script: txtar.Parse([]byte(
			"with grpc connect " + address + " do\nwith stream fixture.Service/Watch --wait-for-ready do\nend\nend\n"))})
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

func (r fixedResolver) Build(_ resolver.Target, cc resolver.ClientConn, _ resolver.BuildOptions) (resolver.Resolver, error) {
	if err := cc.UpdateState(resolver.State{Addresses: []resolver.Address{{Addr: r.address}}}); err != nil {
		return nil, err
	}
	return r, nil
}

func (fixedResolver) ResolveNow(resolver.ResolveNowOptions) {}
func (fixedResolver) Close()                                {}

func TestProgrammaticOptions(t *testing.T) {
	_, address := tcpServer(t, false)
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
