package builtins_test

import (
	"strings"
	"testing"

	"git.tatikoma.dev/corpix/testharness/ext/builtins"
	"git.tatikoma.dev/corpix/testharness/ext/ns"
	"git.tatikoma.dev/corpix/testscript"
)

// nsTestDir is a syntactically valid namespace directory: entering a
// namespace is the Linux integration tests' business, not Toolbox's.
const nsTestDir = "/run/netns"

func TestToolbox(t *testing.T) {
	t.Run("installs the claimed sections", func(t *testing.T) {
		reg, err := builtins.Toolbox(ns.Config{Directory: nsTestDir})
		if err != nil {
			t.Fatalf("Toolbox: %v", err)
		}
		if got, want := strings.Join(reg.Names(), ","), ns.Name; got != want {
			t.Fatalf("Names = %q; want %q", got, want)
		}
		// The built toolbox installs a working ns command.
		engine := testscript.NewEngine()
		if err := reg.Install(engine); err != nil {
			t.Fatal(err)
		}
		if _, ok := engine.Lookup(ns.Name); !ok {
			t.Errorf("the %s command is not installed", ns.Name)
		}
	})

	t.Run("an empty toolbox builds", func(t *testing.T) {
		reg, err := builtins.Toolbox()
		if err != nil {
			t.Fatalf("Toolbox: %v", err)
		}
		if names := reg.Names(); len(names) != 0 {
			t.Errorf("Names = %v; want none", names)
		}
	})

	t.Run("rejects unclaimed sections", func(t *testing.T) {
		_, err := builtins.Toolbox(ns.Config{Directory: nsTestDir}, struct{ Unclaimed int }{})
		if err == nil || !strings.Contains(err.Error(), "no standard extension claims section") {
			t.Fatalf("error = %v; want the unclaimed-section rejection", err)
		}
	})

	t.Run("rejects duplicate sections", func(t *testing.T) {
		_, err := builtins.Toolbox(ns.Config{Directory: nsTestDir}, ns.Config{Directory: nsTestDir})
		if err == nil || !strings.Contains(err.Error(), "duplicate ns configuration section") {
			t.Fatalf("error = %v; want the duplicate-section rejection", err)
		}
	})

	t.Run("reports invalid sections", func(t *testing.T) {
		_, err := builtins.Toolbox(ns.Config{Directory: ""})
		if err == nil || !strings.Contains(err.Error(), "ns.directory") {
			t.Fatalf("error = %v; want the section validation error", err)
		}
	})
}

// The toolbox result satisfies the shared registry contract: a distribution
// may reconfigure a builtin through the registry before materialization.
func TestToolboxRegistryIsConfigurable(t *testing.T) {
	reg, err := builtins.Toolbox(ns.Config{Directory: nsTestDir})
	if err != nil {
		t.Fatalf("Toolbox: %v", err)
	}
	if err := reg.Override(ns.Name, ns.WithDirectory("other")); err != nil {
		t.Fatalf("Override: %v", err)
	}
	if _, ok := reg.Get(ns.Name); !ok {
		t.Error("the extension disappeared")
	}
	if reg.Register(&namedStub{name: ns.Name}) {
		t.Error("Register accepted a duplicate of a builtin")
	}
}

// namedStub is a minimal extension for the duplicate check.
type namedStub struct{ name string }

func (s *namedStub) Name() string                     { return s.name }
func (s *namedStub) Install(*testscript.Engine) error { return nil }
