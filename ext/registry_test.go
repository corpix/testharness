package ext_test

import (
	"context"
	"strings"
	"testing"

	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext"

	"git.tatikoma.dev/corpix/testscript"
)

// stub is a minimal extension: it records the engines it was installed on.
type stub struct {
	name    string
	install func(*testscript.Engine) error
	engines []*testscript.Engine
}

func newStub(name string) *stub { return &stub{name: name} }

func (s *stub) Name() string { return s.name }

func (s *stub) Install(engine *testscript.Engine) error {
	s.engines = append(s.engines, engine)
	if s.install != nil {
		return s.install(engine)
	}
	return nil
}

// configurable wraps a stub with the option interface: options record
// themselves on the copy and may fail on demand.
type configurable struct {
	stub
	opts []string
	fail error
}

func newConfigurable(name string) *configurable {
	return &configurable{stub: stub{name: name}}
}

type recordOption string

func (o recordOption) Apply(e ext.Extension) error {
	c, ok := e.(*configurable)
	if !ok {
		return errors.Wrapf(ext.ErrInvalidOption, "option %q does not apply to %T", o, e)
	}
	if c.fail != nil {
		return c.fail
	}
	c.opts = append(c.opts, string(o))
	return nil
}

func (c *configurable) With(opts ...ext.Option) (ext.Extension, error) {
	clone := &configurable{
		stub: stub{name: c.name, install: c.install},
		opts: append([]string(nil), c.opts...),
		fail: c.fail,
	}
	for _, opt := range opts {
		if err := opt.Apply(clone); err != nil {
			return nil, err
		}
	}
	return clone, nil
}

func TestRegisterAndGet(t *testing.T) {
	r := ext.NewRegistry()
	if !r.Register(newStub("a")) {
		t.Fatal("Register reported false for a fresh name")
	}
	if r.Register(newStub("a")) {
		t.Error("Register accepted a duplicate name")
	}
	if r.Register(nil) {
		t.Error("Register accepted a nil extension")
	}
	if r.Register(newStub("")) {
		t.Error("Register accepted an empty name")
	}
	if _, ok := r.Get("missing"); ok {
		t.Error("Get found an unregistered name")
	}
	if e, ok := r.Get("a"); !ok || e.Name() != "a" {
		t.Errorf("Get = %v, %v; want the registered extension", e, ok)
	}
	if got, want := strings.Join(r.Names(), ","), "a"; got != want {
		t.Errorf("Names = %q; want %q", got, want)
	}
}

func TestMustRegisterPanics(t *testing.T) {
	r := ext.NewRegistry()
	r.MustRegister(newStub("a"))
	for _, tc := range []struct {
		name string
		e    ext.Extension
		want string
	}{
		{"duplicate", newStub("a"), "already registered"},
		{"nil", nil, "<nil>"},
		{"unnamed", newStub(""), "unnamed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				r := recover()
				err, ok := r.(error)
				if !ok || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("recover = %v; want an error containing %q", r, tc.want)
				}
			}()
			r.MustRegister(tc.e)
			t.Fatal("MustRegister returned")
		})
	}
}

func TestUnregister(t *testing.T) {
	r := ext.NewRegistry()
	r.MustRegister(newStub("a"))
	if !r.Unregister("a") {
		t.Fatal("Unregister reported false for a registered name")
	}
	if r.Unregister("a") {
		t.Error("Unregister reported true twice")
	}
	if _, ok := r.Get("a"); ok {
		t.Error("the extension survived Unregister")
	}
}

func TestMustUnregisterPanics(t *testing.T) {
	defer func() {
		r := recover()
		err, ok := r.(error)
		if !ok || !strings.Contains(err.Error(), "not registered") {
			t.Fatalf("recover = %v; want the not-registered error", r)
		}
	}()
	ext.NewRegistry().MustUnregister("a")
}

func TestOverride(t *testing.T) {
	t.Run("commits applied options", func(t *testing.T) {
		r := ext.NewRegistry()
		c := newConfigurable("a")
		r.MustRegister(c)
		if err := r.Override("a", recordOption("one"), recordOption("two")); err != nil {
			t.Fatalf("Override: %v", err)
		}
		updated, ok := r.Get("a")
		if !ok {
			t.Fatal("the extension disappeared")
		}
		got := updated.(*configurable).opts
		if want := "one,two"; strings.Join(got, ",") != want {
			t.Errorf("opts = %v; want %v", got, want)
		}
		// The registered extension is replaced, not mutated: the original
		// keeps its own options.
		if strings.Join(c.opts, ",") != "" {
			t.Errorf("the original extension was mutated: %v", c.opts)
		}
	})

	t.Run("rejects failures without committing", func(t *testing.T) {
		r := ext.NewRegistry()
		r.MustRegister(newConfigurable("a"))
		if err := r.Override("a", recordOption("first")); err != nil {
			t.Fatalf("Override: %v", err)
		}
		// The registered extension is now the first clone: the failure must
		// poison the registered one, not the discarded original.
		registered, _ := r.Get("a")
		registered.(*configurable).fail = errors.New("option boom")
		if err := r.Override("a", recordOption("second")); err == nil || !strings.Contains(err.Error(), "option boom") {
			t.Fatalf("Override error = %v; want the option failure", err)
		}
		updated, _ := r.Get("a")
		if strings.Join(updated.(*configurable).opts, ",") != "first" {
			t.Errorf("opts = %v; want the extension left untouched", updated.(*configurable).opts)
		}
	})

	for _, tc := range []struct {
		name  string
		setup func(*testing.T, *ext.Registry) ext.Extension
		want  error
	}{
		{"missing", func(*testing.T, *ext.Registry) ext.Extension { return nil }, ext.ErrNotFound},
		{"not configurable", func(t *testing.T, r *ext.Registry) ext.Extension {
			s := newStub("plain")
			r.MustRegister(s)
			return s
		}, ext.ErrNotConfigurable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := ext.NewRegistry()
			tc.setup(t, r)
			name := "missing"
			if tc.name == "not configurable" {
				name = "plain"
			}
			err := r.Override(name, recordOption("x"))
			if !errors.Is(err, tc.want) {
				t.Fatalf("error = %v; want %v", err, tc.want)
			}
		})
	}

	t.Run("rejects an alien option", func(t *testing.T) {
		r := ext.NewRegistry()
		r.MustRegister(newConfigurable("a"))
		r.MustRegister(newConfigurable("b"))
		// The alien option's own failure travels through Override.
		if err := r.Override("a", alienOption{}); err == nil || !strings.Contains(err.Error(), "alien") {
			t.Fatalf("error = %v; want the option's failure", err)
		}
	})

	t.Run("rejects a rename", func(t *testing.T) {
		r := ext.NewRegistry()
		r.MustRegister(newConfigurable("a"))
		err := r.Override("a", renameOption{})
		if !errors.Is(err, ext.ErrInvalidOption) || !strings.Contains(err.Error(), `renamed to "b"`) {
			t.Fatalf("error = %v; want the rename rejection", err)
		}
	})
}

func TestMustOverridePanics(t *testing.T) {
	defer func() {
		r := recover()
		err, ok := r.(error)
		if !ok || !errors.Is(err, ext.ErrNotFound) {
			t.Fatalf("recover = %v; want ErrNotFound", r)
		}
	}()
	ext.NewRegistry().MustOverride("missing", recordOption("x"))
}

// alienOption never applies to any extension.
type alienOption struct{}

func (alienOption) Apply(ext.Extension) error { return errors.New("alien") }

// renameOption applies but changes the extension's name.
type renameOption struct{}

func (renameOption) Apply(e ext.Extension) error {
	c, ok := e.(*configurable)
	if !ok {
		return errors.Wrapf(ext.ErrInvalidOption, "does not apply to %T", e)
	}
	c.name = "b"
	return nil
}

func TestFrozenRegistry(t *testing.T) {
	r := ext.NewRegistry()
	r.MustRegister(newConfigurable("a"))
	r.MustRegister(newStub("plain"))
	r.Freeze()

	if err := r.Override("a", recordOption("x")); !errors.Is(err, ext.ErrFrozen) {
		t.Errorf("Override error = %v; want ErrFrozen", err)
	}
	if _, ok := r.Get("a"); !ok {
		t.Error("the frozen registry lost its extension")
	}

	for _, tc := range []struct {
		name string
		do   func()
		want string
	}{
		{"register", func() { r.Register(newStub("b")) }, "register extension \"b\""},
		{"unregister", func() { r.Unregister("a") }, "unregister extension \"a\""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				r := recover()
				err, ok := r.(error)
				if !ok || !errors.Is(err, ext.ErrFrozen) || !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("recover = %v; want %v with %q", r, ext.ErrFrozen, tc.want)
				}
			}()
			tc.do()
			t.Fatal("the mutation was accepted")
		})
	}
}

func TestInstall(t *testing.T) {
	engine := testscript.NewEngine()
	r := ext.NewRegistry()
	var installed []string
	for _, name := range []string{"c", "a", "b"} {
		s := newStub(name)
		s.install = func(e *testscript.Engine) error {
			installed = append(installed, s.name)
			return nil
		}
		r.MustRegister(s)
	}
	boom := newStub("zboom")
	boom.install = func(*testscript.Engine) error { return errors.New("boom") }
	r.MustRegister(boom)

	if err := r.Install(engine); err == nil || !strings.Contains(err.Error(), `install extension "zboom": boom`) {
		t.Fatalf("error = %v; want the wrapped installation failure", err)
	}
	if got, want := strings.Join(installed, ","), "a,b,c"; got != want {
		t.Errorf("install order = %q; want %q (sorted, stops at the failure)", got, want)
	}

	engine2 := testscript.NewEngine()
	r2 := ext.NewRegistry()
	if err := r2.Install(engine2); err != nil {
		t.Errorf("empty registry: %v", err)
	}
}

// commandStub is an extension whose install registers a script command, so
// Install's outcome is observable through a script.
type commandStub struct {
	name string
}

func (s *commandStub) Name() string { return s.name }

func (s *commandStub) Install(engine *testscript.Engine) error {
	return engine.Register(s.name, testscript.Command(
		testscript.CmdUsage{
			Summary: "emit the extension's name",
		},
		testscript.Handlers{Foreground: func(*testscript.Invocation) (testscript.Task, error) {
			return func(context.Context) (string, string, error) { return s.name + "\n", "", nil }, nil
		}},
	))
}

func TestInstallRegistersCommands(t *testing.T) {
	engine := testscript.NewEngine()
	r := ext.NewRegistry()
	r.MustRegister(&commandStub{name: "first"})
	r.MustRegister(&commandStub{name: "second"})
	if err := r.Install(engine); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"first", "second"} {
		if _, ok := engine.Lookup(name); !ok {
			t.Errorf("%s: not registered on the engine", name)
		}
	}
}
