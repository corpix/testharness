//go:build e2e && linux

package e2e

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"go.yaml.in/yaml/v3"
	"golang.org/x/tools/txtar"

	client "git.tatikoma.dev/corpix/testharness/ext/grpc"
	"git.tatikoma.dev/corpix/testharness/internal/test"
	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	e2edata "git.tatikoma.dev/corpix/testharness/test/data/e2e"
	grpcdata "git.tatikoma.dev/corpix/testharness/test/data/grpc"
)

func TestGRPCConfig(t *testing.T) {
	test.RunCLIDriver(t, e2edata.Files, "grpc/config.txtar", harness)
}

func TestGRPCRPCs(t *testing.T) {
	cfg, dir, env := grpcserver.RPCFixtures(t)
	for _, name := range []string{"rpc", "streams", "descriptors"} {
		t.Run(name, func(t *testing.T) {
			runScriptFixture(t, grpcdata.Files, name+".txtar", cfg, dir, nil, env)
		})
	}
}

func TestGRPCTransport(t *testing.T) {
	files, env := grpcserver.TransportFixtures(t)
	timeout := "5s"
	cfg := client.Config{Defaults: client.Options{Timeout: &timeout}}
	runScriptFixture(t, grpcdata.Files, "transport.txtar", cfg, t.TempDir(), files, env)
}

// runScriptFixture runs one embedded script against the packaged CLI with a
// generated configuration file and environment.
func runScriptFixture(
	t *testing.T,
	fixtures fs.FS,
	name string,
	cfg client.Config,
	configDir string,
	files []txtar.File,
	env []string,
) {
	t.Helper()
	data, err := fs.ReadFile(fixtures, name)
	if err != nil {
		t.Fatal(err)
	}
	archive := txtar.Parse(data)
	archive.Files = append(archive.Files, files...)
	script := test.WriteScript(t, string(txtar.Format(archive)))
	config := filepath.Join(configDir, name+".yaml")
	data, err = yaml.Marshal(struct {
		GRPC client.Config `yaml:"grpc"`
	}{GRPC: cfg})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(config, data, 0o600); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, harness, "-c", config, "run", "-v", "-C", t.TempDir(), script)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), env...)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}

func TestGRPCSignalCancellation(t *testing.T) {
	server, address := grpcserver.TCP(t, false)
	source, err := e2edata.Files.ReadFile("grpc/signal.txtar")
	if err != nil {
		t.Fatal(err)
	}
	script := test.WriteScript(t, string(source))
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, harness, "run", "-v", script)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), "TCP="+address)
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	select {
	case <-server.Started:
	case err := <-done:
		t.Fatalf("client exited before the stream reached the server: %v\n%s", err, &log)
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 130 {
			t.Fatalf("expected exit status 130, got %v\n%s", err, &log)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-server.Stopped:
	case <-ctx.Done():
		t.Fatal("SIGINT did not cancel the stream on the server")
	}
}

func TestGRPCNamespaceReconnect(t *testing.T) {
	name, _ := netns(t, "grpc")
	servers := grpcserver.InNamespace(t, filepath.Join("/run/netns", name))
	origin, err := os.Readlink("/proc/self/ns/net")
	if err != nil {
		t.Fatal(err)
	}
	source, err := e2edata.Files.ReadFile("grpc/namespace.txtar")
	if err != nil {
		t.Fatal(err)
	}
	script := test.WriteScript(t, string(source))
	gate := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, harness, "run", script)
	cmd.Env = append(
		os.Environ(),
		"NS="+name,
		"ABSTRACT="+servers.Abstract,
		"TARGET="+servers.Target,
		"ORIGIN="+origin,
		"GATE="+gate,
	)
	type completion struct {
		output []byte
		err    error
	}
	done := make(chan completion, 1)
	go func() {
		output, err := cmd.CombinedOutput()
		done <- completion{output, err}
	}()
	for {
		if _, err := os.Stat(filepath.Join(gate, "rotate")); err == nil {
			break
		} else if !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		select {
		case result := <-done:
			t.Fatalf("script exited before reconnect barrier: %v\n%s", result.err, result.output)
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		case <-time.After(20 * time.Millisecond):
		}
	}
	servers.Rotate(t)
	if err := os.WriteFile(filepath.Join(gate, "ready"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	result := <-done
	if result.err != nil {
		t.Fatalf("%v\n%s", result.err, result.output)
	}
}
