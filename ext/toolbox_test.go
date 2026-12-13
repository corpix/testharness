package ext_test

import (
	"strings"
	"testing"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext"
	"git.tatikoma.dev/corpix/testharness/ext/ns"

	"git.tatikoma.dev/corpix/testscript"
)

// nsTestDir is a syntactically valid namespace directory: entering a
// namespace is the Linux integration tests' business, not Toolbox's.
const nsTestDir = "/run/netns"

func TestToolbox(t *testing.T) {
	t.Run("installs the claimed sections", func(t *testing.T) {
		reg, err := ext.Toolbox(ns.Config{Directory: nsTestDir})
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
		reg, err := ext.Toolbox()
		if err != nil {
			t.Fatalf("Toolbox: %v", err)
		}
		if names := reg.Names(); len(names) != 0 {
			t.Errorf("Names = %v; want none", names)
		}
	})

	t.Run("rejects unclaimed sections", func(t *testing.T) {
		_, err := ext.Toolbox(struct{ Unclaimed int }{})
		if err == nil || !strings.Contains(err.Error(), "no standard extension claims section") {
			t.Fatalf("error = %v; want the unclaimed-section rejection", err)
		}
	})

	t.Run("rejects duplicate sections", func(t *testing.T) {
		_, err := ext.Toolbox(ns.Config{Directory: nsTestDir}, ns.Config{Directory: nsTestDir})
		if err == nil || !strings.Contains(err.Error(), `duplicate "ns" configuration section`) {
			t.Fatalf("error = %v; want the duplicate-section rejection", err)
		}
	})

	t.Run("reports invalid sections", func(t *testing.T) {
		_, err := ext.Toolbox(ns.Config{Directory: ""})
		if err == nil || !strings.Contains(err.Error(), "ns.directory") {
			t.Fatalf("error = %v; want the section validation error", err)
		}
	})
}

type toolboxSection struct {
	Fail error
	Name string
}

// aliasSection is a distinct section type whose builder claims an already
// used extension name.
type aliasSection struct{}

// TestRegister drives the registration contract with a local builder: the
// section type claims the build, duplicates panic, and the built extension
// lands in the registry under its name.
func TestRegister(t *testing.T) {
	ext.Register(func(cfg toolboxSection) (ext.Extension, error) {
		if cfg.Fail != nil {
			return nil, cfg.Fail
		}
		return &toolboxExtension{name: cfg.Name}, nil
	})

	reg, err := ext.Toolbox(toolboxSection{Name: "local"})
	if err != nil {
		t.Fatalf("Toolbox: %v", err)
	}
	if _, ok := reg.Get("local"); !ok {
		t.Error("the built extension is not registered")
	}

	t.Run("builder errors propagate", func(t *testing.T) {
		_, err := ext.Toolbox(toolboxSection{Fail: errors.New("boom")})
		if err == nil || !strings.Contains(err.Error(), "boom") {
			t.Fatalf("error = %v; want the builder failure", err)
		}
	})

	t.Run("a second builder claiming the name is a duplicate", func(t *testing.T) {
		ext.Register(func(aliasSection) (ext.Extension, error) {
			return &toolboxExtension{name: "local"}, nil
		})
		// Both sections in one toolbox: the first claims "local", the second
		// builds an extension of the same name.
		_, err := ext.Toolbox(toolboxSection{Name: "local"}, aliasSection{})
		if err == nil || !strings.Contains(err.Error(), `duplicate "local" configuration section`) {
			t.Fatalf("error = %v; want the duplicate-name rejection", err)
		}
	})

	t.Run("duplicate registration panics", func(t *testing.T) {
		defer func() {
			r := recover()
			err, ok := r.(error)
			if !ok || !strings.Contains(err.Error(), "already registered") {
				t.Fatalf("recover = %v; want the duplicate rejection", r)
			}
		}()
		ext.Register(func(toolboxSection) (ext.Extension, error) { return nil, nil })
	})
}

// The toolbox result satisfies the shared registry contract: a distribution
// may reconfigure a builtin through the registry before materialization.
func TestToolboxRegistryIsConfigurable(t *testing.T) {
	reg, err := ext.Toolbox(ns.Config{Directory: nsTestDir})
	if err != nil {
		t.Fatalf("Toolbox: %v", err)
	}
	original, _ := reg.Get(ns.Name)
	if err := reg.Override(
		ns.Name,
		ext.NSOptions(ns.WithDirectory("")),
		ext.NSOptions(ns.WithDirectory("other")),
	); err != nil {
		t.Fatalf("Override: %v", err)
	}
	updated, ok := reg.Get(ns.Name)
	if !ok || updated == original {
		t.Fatal("the override did not replace the extension")
	}
	if err := reg.Override(ns.Name, ext.NSOptions(ns.WithEnter(nil))); err == nil {
		t.Fatal("Override accepted a nil enter")
	}
	if err := reg.Override(ns.Name, ext.GRPCOptions()); !errors.Is(err, ext.ErrInvalidOption) {
		t.Fatalf("Override error = %v; want ErrInvalidOption", err)
	}
	if got, _ := reg.Get(ns.Name); got != updated {
		t.Fatal("a failed override replaced the extension")
	}
	if reg.Register(&toolboxExtension{name: ns.Name}) {
		t.Error("Register accepted a duplicate of a builtin")
	}
}

// toolboxExtension is a minimal extension for the builder tests.
type toolboxExtension struct{ name string }

func (e *toolboxExtension) Name() string                     { return e.name }
func (e *toolboxExtension) Install(*testscript.Engine) error { return nil }

func TestBuildRegistryWithOptions(t *testing.T) {
	type section struct{ Name string }
	directory := t.TempDir()
	ext.RegisterWithOptions(func(cfg section, opts ext.BuildOptions) (ext.Extension, error) {
		if opts.ConfigDirectory != directory {
			return nil, errors.Errorf("config directory = %q, want %q", opts.ConfigDirectory, directory)
		}
		return &toolboxExtension{name: cfg.Name}, nil
	})

	reg, err := ext.BuildRegistry(ext.BuildOptions{ConfigDirectory: directory},
		section{Name: "configured"}, ns.Config{Directory: nsTestDir})
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"configured", ns.Name} {
		if _, ok := reg.Get(name); !ok {
			t.Errorf("missing extension %q", name)
		}
	}
}
