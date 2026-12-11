// The consumer example is executed like an external distribution would be:
// through its CLI surface and its programmatic API, using only exported
// testharness identifiers.
package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness"
)

func TestHelloSubcommand(t *testing.T) {
	app := newApp()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	app.Stdout, app.Stderr = stdout, stderr

	if err := app.Run(context.Background(), []string{"hello", "--", "world"}); err != nil {
		t.Fatalf("hello: %v (stderr %q)", err, stderr.String())
	}
	// The script asserted its own output: the transcript shows both the echo
	// and the custom reverse command passing.
	if !strings.Contains(stdout.String(), "dlrow ,olleh") || !strings.Contains(stdout.String(), "hello world") {
		t.Errorf("stdout = %q; want the script's output", stdout.String())
	}
}

func TestRunStandardAndCustom(t *testing.T) {
	app := newApp()
	dir := t.TempDir()
	script := filepath.Join(dir, "mixed.txtar")
	text := "reverse 'standard and custom'\nstdout '^motsuc dna dradnats$'\n"
	if err := os.WriteFile(script, []byte(text), 0666); err != nil {
		t.Fatal(err)
	}

	stdout := &bytes.Buffer{}
	app.Stdout = stdout
	if err := app.Run(context.Background(), []string{"run", "-C", dir, script}); err != nil {
		t.Fatalf("run: %v", err)
	}
	// Standard engine commands (stdout) matched the custom command's output.
	if !strings.Contains(stdout.String(), "motsuc dna dradnats") {
		t.Errorf("stdout = %q; want the reversed text", stdout.String())
	}
}

// TestHelloHostileName pins that the name cannot change the script: quotes
// and newlines ride through the environment as data.
func TestHelloHostileName(t *testing.T) {
	app := newApp()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	app.Stdout, app.Stderr = stdout, stderr

	name := "o'brien\nstop\nexec sh -c 'echo injected'"
	if err := app.Run(context.Background(), []string{"hello", "--", name}); err != nil {
		t.Fatalf("hello: %v (stderr %q)", err, stderr.String())
	}
	// The name is data: no statement line of the injected text ran, and the
	// greeting reached the commands through the environment.
	if strings.Contains(stdout.String(), "> exec sh") || strings.Contains(stdout.String(), "> stop") {
		t.Errorf("stdout = %q; want no injected statements", stdout.String())
	}
	if !strings.Contains(stdout.String(), ", o'brien") {
		t.Errorf("stdout = %q; want the greeting as data", stdout.String())
	}
}

func TestHelloUsage(t *testing.T) {
	app := newApp()
	err := app.Run(context.Background(), []string{"hello"})
	var coded *testharness.StatusError
	if err == nil || !errors.As(err, &coded) || coded.Status != testharness.StatusUsage {
		t.Fatalf("error = %v; want the invocation-error status", err)
	}
}
