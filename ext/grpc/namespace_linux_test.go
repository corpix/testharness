//go:build linux

package grpc_test

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/tools/txtar"

	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	"git.tatikoma.dev/corpix/testharness/internal/test/namespace"
	"git.tatikoma.dev/corpix/testscript"
)

func TestNamespaceNetwork(t *testing.T) {
	namespace.Run(t, testNamespaceNetwork)
}

func testNamespaceNetwork(t *testing.T) {
	dir := namespace.Named(t, "isolated")
	entry := filepath.Join(dir, "isolated")
	servers := grpcserver.InNamespace(t, entry)
	cfg, err := testharness.Defaults[testharness.Config]()
	if err != nil {
		t.Fatal(err)
	}
	cfg.NS.Directory = dir
	app, err := testharness.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	engine, err := app.Engine()
	if err != nil {
		t.Fatal(err)
	}
	origin, err := os.Readlink("/proc/thread-self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	if err := engine.Register(
		"rotate",
		testscript.Command(
			testscript.CmdUsage{},
			testscript.Handlers{Foreground: testscript.Inline(func(inv *testscript.Invocation) error {
				seen, err := os.Readlink("/proc/thread-self/ns/net")
				if err != nil {
					return err
				}
				if seen != origin {
					return fmt.Errorf("namespace restored to %s, expected %s", seen, origin)
				}
				// The named connection only has its captured handle from here on.
				if err := os.Remove(entry); err != nil {
					return err
				}
				servers.Rotate(t)
				return nil
			})},
		),
	); err != nil {
		t.Fatal(err)
	}
	archive := txtar.Parse([]byte(`
ns isolated do
    with grpc connect $ABSTRACT --plaintext --timeout 5s do
        call fixture.Service/Get
        stdout '"ready":true'
    end
end
ns isolated grpc connect $TARGET --plaintext --timeout 10s --connect-timeout 5s &conn
grpc call *conn fixture.Service/Get
stdout '"ready":true'
rotate
grpc call *conn fixture.Service/Get --wait-for-ready
stdout '"ready":true'
cancel *conn
wait *conn
`))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var log bytes.Buffer
	_, err = app.RunScript(ctx, &testharness.Run{
		Workdir: t.TempDir(), Script: archive, Log: &log,
		Environ: append(os.Environ(), "TARGET="+servers.Target, "ABSTRACT="+servers.Abstract),
	})
	if err != nil {
		t.Fatalf("%v\n%s", err, &log)
	}
}
