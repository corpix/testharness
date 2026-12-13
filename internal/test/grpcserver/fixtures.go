package grpcserver

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/tools/txtar"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/types/descriptorpb"

	client "git.tatikoma.dev/corpix/testharness/ext/grpc"
)

func listen(t testing.TB, network, address string) net.Listener {
	t.Helper()
	listener, err := net.Listen(network, address)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	return listener
}

// TCP starts a server on an ephemeral loopback port.
func TCP(t testing.TB, alpha bool, opts ...grpc.ServerOption) (*Server, string) {
	t.Helper()
	server := New(t, alpha, opts...)
	listener := listen(t, "tcp4", "127.0.0.1:0")
	server.Serve(t, listener)
	return server, listener.Addr().String()
}

// RPCFixtures starts the services used by the RPC, streaming, and descriptor
// scripts. dir contains their configuration-relative descriptor set.
func RPCFixtures(t testing.TB) (cfg client.Config, dir string, env []string) {
	t.Helper()
	server, address := TCP(t, false)
	_, alpha := TCP(t, true)
	dir = t.TempDir()
	data, err := proto.Marshal(&descriptorpb.FileDescriptorSet{
		File: []*descriptorpb.FileDescriptorProto{protodesc.ToFileDescriptorProto(server.File)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fixture.pb"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	plaintext := true
	descriptorSet, timeout, send, recv := "fixture.pb", "5s", int32(8), int32(16)
	plain := client.Options{Plaintext: &plaintext}
	headers := map[string][]string{"authorization": {"invalid inherited token"}}
	cfg = client.Config{
		Defaults: client.Options{Timeout: &timeout, Headers: &headers},
		Endpoints: map[string]client.Endpoint{
			address: {Options: plain},
			"main":  {Target: &address, Options: plain},
			"alpha": {Target: &alpha, Options: plain},
			"local": {Target: &address, Options: client.Options{Plaintext: &plaintext, Protoset: &descriptorSet}},
			"limited": {
				Target: &address,
				Options: client.Options{
					Plaintext: &plaintext,
					Protoset:  &descriptorSet,
					MaxSend:   &send,
					MaxRecv:   &recv,
				},
			},
		},
	}
	return cfg, dir, []string{"TCP=" + address, "TOKEN=local-token"}
}

// TransportFixtures starts Unix, TLS, and mutual TLS endpoints and returns
// the certificate files and endpoint variables used by the transport script.
func TransportFixtures(t testing.TB) ([]txtar.File, []string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix sockets in this fixture require a Unix platform")
	}
	ca, key, caPEM := makeCA(t)
	serverTLS, _, _ := makeLeaf(t, ca, key, false)
	_, clientPEM, clientKey := makeLeaf(t, ca, key, true)
	_, tlsAddress := TCP(
		t,
		false,
		grpc.Creds(credentials.NewTLS(&tls.Config{Certificates: []tls.Certificate{serverTLS}})),
	)
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	_, mutualAddress := TCP(t, false, grpc.Creds(credentials.NewTLS(&tls.Config{
		Certificates: []tls.Certificate{serverTLS}, ClientCAs: pool, ClientAuth: tls.RequireAndVerifyClientCert,
	})))
	server := New(t, false)
	unixPath := filepath.Join(t.TempDir(), "socket")
	server.Serve(t, listen(t, "unix", unixPath))
	var abstract string
	if runtime.GOOS == "linux" {
		listener := listen(
			t,
			"unix",
			"@"+strings.ReplaceAll(t.Name(), "/", "-")+"-"+strconv.FormatInt(time.Now().UnixNano(), 10),
		)
		server.Serve(t, listener)
		abstract = "unix-abstract:" + strings.TrimPrefix(listener.Addr().String(), "@")
	}
	files := []txtar.File{
		{Name: "ca.pem", Data: caPEM},
		{Name: "client.pem", Data: clientPEM},
		{Name: "client.key", Data: clientKey},
	}
	env := []string{"UNIX=unix://" + unixPath, "ABSTRACT=" + abstract, "TLS=" + tlsAddress, "MTLS=" + mutualAddress}
	return files, env
}

func makeCA(t testing.TB) (*x509.Certificate, *ecdsa.PrivateKey, []byte) {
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

func makeLeaf(
	t testing.TB,
	ca *x509.Certificate,
	signer *ecdsa.PrivateKey,
	isClient bool,
) (tls.Certificate, []byte, []byte) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"fixture.local"},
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
