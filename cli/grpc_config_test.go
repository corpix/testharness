package cli_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestGRPCConfiguration(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "testharness.yaml")
	write(t, path, `grpc:
  defaults:
    timeout: 10s
    max-recv-message-size: 64
    max-send-message-size: 64
    plaintext: true
    headers:
      x-foo: [one]
  endpoints:
    "localhost:50052":
      timeout: 0s
      max-recv-message-size: 0
      max-send-message-size: 0
      plaintext: false
      authority: ""
      import-path: []
      headers: {}
`)
	shown, stderr, err := inProcess(t, "-c", path, "config", "show")
	if err != nil || stderr.Len() != 0 {
		t.Fatalf("show: %v, %s", err, stderr)
	}
	for _, want := range []string{"localhost:50052:", "timeout: 0s", "max-recv-message-size: 0", "max-send-message-size: 0", "plaintext: false", "authority: \"\"", "import-path: []", "headers: {}"} {
		if !strings.Contains(shown.String(), want) {
			t.Errorf("missing %q in %s", want, shown)
		}
	}
	write(t, path, shown.String())
	again, stderr, err := inProcess(t, "-c", path, "config", "show")
	if err != nil || stderr.Len() != 0 || !bytes.Equal(again.Bytes(), shown.Bytes()) {
		t.Fatalf("round trip: %v, %s, %s", err, stderr, again)
	}
	schema, _, err := inProcess(t, "config", "schema")
	if err != nil || !json.Valid(schema.Bytes()) {
		t.Fatalf("schema: %v, %s", err, schema)
	}
	for _, field := range []string{"max-recv-message-size", "max-send-message-size", "endpoints", "additionalProperties"} {
		if !strings.Contains(schema.String(), "\""+field+"\"") {
			t.Errorf("schema missing %q", field)
		}
	}
	for _, invalid := range []struct{ options, want string }{
		{"unknown: true", "field unknown"},
		{"max-send-message-size: 2147483648", "2147483648"},
		{"max-recv-message-size: -1", "nonnegative"},
		{"plaintext: true, insecure: true", "conflicts"},
		{"cacert: ca.pem, insecure: true", "conflicts"},
		{"cert: client.pem", "supplied together"},
		{"headers: {X-foo: [one], x-foo: [two]}", "duplicate metadata"},
		{"timeout: -1s", "nonnegative"},
	} {
		write(t, path, "grpc:\n  endpoints:\n    target: {"+invalid.options+"}\n")
		out, _, err := inProcess(t, "-c", path, "config", "validate")
		requireConfigError(t, out, err, invalid.want)
	}
}

func TestGRPCConfigAndScriptPaths(t *testing.T) {
	dir := t.TempDir()
	work := t.TempDir()
	config := filepath.Join(dir, "grpc.yaml")
	write(t, config, "grpc:\n  endpoints:\n    local:\n      target: localhost:1\n      proto: [primary.proto]\n")
	write(t, filepath.Join(dir, "primary.proto"), `syntax = "proto3"; package configured; service Api {}`)
	path := filepath.Join(dir, "script.txtar")
	write(t, path, `with grpc connect local do
    list
    stdout '^configured.Api$'
end
cd nested
with grpc connect local --proto secondary.proto do
    list
    stdout '^script.Api$'
end
-- nested/secondary.proto --
syntax = "proto3"; package script; service Api {}
`)
	_, stderr, err := inProcess(t, "-c", config, "run", "-q", "-C", work, path)
	if err != nil {
		t.Fatalf("run with config and script paths: %v\n%s", err, stderr)
	}
	if _, err := os.Stat(filepath.Join(work, "nested", "secondary.proto")); err != nil {
		t.Fatal(err)
	}
}
