// Composition tests for the built-in iter command: the shared fixture
// scripts run through the standard toolbox, in process.
package testharness_test

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"testing"
	"time"

	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testharness/ext"
	client "git.tatikoma.dev/corpix/testharness/ext/grpc"
	"git.tatikoma.dev/corpix/testharness/internal/test/grpcserver"
	iterdata "git.tatikoma.dev/corpix/testharness/test/data/iter"
	"golang.org/x/tools/txtar"
)

// iterFixture parses one embedded iter fixture archive.
func iterFixture(t *testing.T, name string) *txtar.Archive {
	t.Helper()
	data, err := fs.ReadFile(iterdata.Files, name)
	if err != nil {
		t.Fatal(err)
	}
	return txtar.Parse(data)
}

// executeIter runs one archive through the app with the given environment
// and returns the transcript.
func executeIter(t *testing.T, app *testharness.App, archive *txtar.Archive, env ...string) (string, error) {
	t.Helper()
	var log bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	_, err := app.RunScript(ctx, &testharness.Run{
		Script: archive, Workdir: t.TempDir(),
		Environ: append(os.Environ(), env...), Log: &log,
	})
	return log.String(), err
}

func TestIterCompositionFixture(t *testing.T) {
	log, err := executeIter(t, newApp(t), iterFixture(t, "composition.txtar"))
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
}

func TestIterGRPCFixture(t *testing.T) {
	serverCfg, dir, env := grpcserver.RPCFixtures(t)
	cfg, err := testharness.Defaults[testharness.Config]()
	if err != nil {
		t.Fatal(err)
	}
	cfg.GRPC = serverCfg
	app, err := testharness.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := app.Extensions().Override(client.Name, ext.GRPCOptions(client.WithConfigDirectory(dir))); err != nil {
		t.Fatal(err)
	}
	log, err := executeIter(t, app, iterFixture(t, "grpc.txtar"), env...)
	if err != nil {
		t.Fatalf("%v\n%s", err, log)
	}
}
