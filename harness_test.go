package testharness_test

import (
	"context"
	"os"
	"testing"

	"git.tatikoma.dev/corpix/testharness"
	"git.tatikoma.dev/corpix/testscript"
	"git.tatikoma.dev/corpix/testscript/scripttest"
)

func TestHello(t *testing.T) {
	engine, err := testharness.NewEngine()
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.Open("testdata/hello.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer script.Close()
	state, err := testscript.NewState(context.Background(), t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	scripttest.Run(t, engine, state, script.Name(), script)
}
