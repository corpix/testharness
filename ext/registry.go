package ext

import (
	"sort"
	"sync"

	"git.tatikoma.dev/corpix/atlas/errors"

	"git.tatikoma.dev/corpix/testscript"
)

// A Registry maintains the named extensions of a distribution and the
// matchers its match command recognizes. It is safe for concurrent use. A
// frozen registry rejects every mutation: the application freezes its
// registry when it materializes the engine, so a running toolbox cannot
// change under a script.
type Registry struct {
	mu       sync.RWMutex
	frozen   bool
	items    map[string]Extension
	matchers map[string]testscript.Matcher
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry {
	return &Registry{items: map[string]Extension{}}
}

// Register makes e available under its own name and reports whether it was
// registered: a nil extension, an empty name, or a name that is already
// taken yields false. Register panics on a frozen registry; mutation after
// the engine was materialized is a distribution defect.
func (r *Registry) Register(e Extension) bool {
	if e == nil {
		return false
	}
	name := e.Name()
	if name == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frozen {
		panic(errors.Errorf("register extension %q: %w", name, ErrFrozen))
	}
	if _, dup := r.items[name]; dup {
		return false
	}
	if r.items == nil {
		r.items = map[string]Extension{}
	}
	r.items[name] = e
	return true
}

// MustRegister registers e and panics when Register would report false: a
// duplicate name, an empty name, or a nil extension are distribution
// defects, not outcomes a caller should handle.
func (r *Registry) MustRegister(e Extension) {
	if !r.Register(e) {
		name := "<nil>"
		if e != nil {
			name = e.Name()
		}
		panic(errors.Errorf("register extension %q: nil, unnamed, or already registered", name))
	}
}

// Unregister removes the extension registered under name and reports whether
// it was present. Unregister panics on a frozen registry.
func (r *Registry) Unregister(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frozen {
		panic(errors.Errorf("unregister extension %q: %w", name, ErrFrozen))
	}
	if _, ok := r.items[name]; !ok {
		return false
	}
	delete(r.items, name)
	return true
}

// MustUnregister unregisters name and panics when it was not present.
func (r *Registry) MustUnregister(name string) {
	if !r.Unregister(name) {
		panic(errors.Errorf("unregister extension %q: not registered", name))
	}
}

// Override applies opts to the extension registered under name and replaces
// it with the result. The registered extension is replaced only when every
// option applies and the result keeps the name; a failed Override leaves the
// registered extension untouched. Overrides on a frozen registry report
// [ErrFrozen] instead of panicking.
func (r *Registry) Override(name string, opts ...Option) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frozen {
		return errors.Wrapf(ErrFrozen, "override extension %q", name)
	}
	e, ok := r.items[name]
	if !ok {
		return errors.Wrapf(ErrNotFound, "override extension %q", name)
	}
	cfg, ok := e.(Configurable)
	if !ok {
		return errors.Wrapf(ErrNotConfigurable, "override extension %q", name)
	}
	updated, err := cfg.With(opts...)
	if err != nil {
		return errors.Wrapf(err, "override extension %q", name)
	}
	if updated == nil {
		return errors.Errorf("override extension %q: the options produced no extension", name)
	}
	if updated.Name() != name {
		return errors.Wrapf(ErrInvalidOption, "override extension %q: renamed to %q", name, updated.Name())
	}
	r.items[name] = updated
	return nil
}

// MustOverride overrides name and panics when Override reports an error.
func (r *Registry) MustOverride(name string, opts ...Option) {
	if err := r.Override(name, opts...); err != nil {
		panic(err)
	}
}

// Get returns the extension registered under name.
func (r *Registry) Get(name string) (Extension, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	e, ok := r.items[name]
	return e, ok
}

// RegisterMatcher makes matcher available to the registry's match command
// under name: scripts select it with the case option that spells the name.
// A nil matcher, an empty name, or a name that is already registered is an
// error; the match command's own construction rejects invalid names and
// collisions with the built-in modes when the registry installs, before any
// script runs. RegisterMatcher reports [ErrFrozen] on a frozen registry.
func (r *Registry) RegisterMatcher(name string, matcher testscript.Matcher) error {
	if name == "" {
		return errors.Wrap(ErrInvalidOption, "register matcher: empty name")
	}
	if matcher == nil {
		return errors.Wrapf(ErrInvalidOption, "register matcher %q: nil matcher", name)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frozen {
		return errors.Wrapf(ErrFrozen, "register matcher %q", name)
	}
	if _, dup := r.matchers[name]; dup {
		return errors.Wrapf(ErrInvalidOption, "register matcher %q: already registered", name)
	}
	if r.matchers == nil {
		r.matchers = map[string]testscript.Matcher{}
	}
	r.matchers[name] = matcher
	return nil
}

// MustRegisterMatcher registers matcher and panics when RegisterMatcher
// would report an error: configuration defects, not outcomes a caller
// should handle.
func (r *Registry) MustRegisterMatcher(name string, matcher testscript.Matcher) {
	if err := r.RegisterMatcher(name, matcher); err != nil {
		panic(err)
	}
}

// UnregisterMatcher removes the matcher registered under name and reports
// whether it was present. UnregisterMatcher panics on a frozen registry.
func (r *Registry) UnregisterMatcher(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.frozen {
		panic(errors.Errorf("unregister matcher %q: %w", name, ErrFrozen))
	}
	if _, ok := r.matchers[name]; !ok {
		return false
	}
	delete(r.matchers, name)
	return true
}

// MustUnregisterMatcher unregisters name and panics when it was not
// present.
func (r *Registry) MustUnregisterMatcher(name string) {
	if !r.UnregisterMatcher(name) {
		panic(errors.Errorf("unregister matcher %q: not registered", name))
	}
}

// MatcherNames returns the registered matcher names in sorted order.
func (r *Registry) MatcherNames() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.matchers))
	for name := range r.matchers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Matchers returns a copy of the registered matchers, keyed by name.
func (r *Registry) Matchers() map[string]testscript.Matcher {
	r.mu.RLock()
	defer r.mu.RUnlock()
	matchers := make(map[string]testscript.Matcher, len(r.matchers))
	for name, matcher := range r.matchers {
		matchers[name] = matcher
	}
	return matchers
}

// Names returns the registered names in sorted order.
func (r *Registry) Names() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	names := make([]string, 0, len(r.items))
	for name := range r.items {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// Freeze rejects every later mutation. Freezing an already frozen registry
// does nothing.
func (r *Registry) Freeze() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.frozen = true
}

// Install assembles the registry's match command from its matchers, when
// any are registered, and registers every extension's commands and
// conditions on the engine, in sorted name order. A failing extension or a
// matcher configuration error stops the installation.
func (r *Registry) Install(engine *testscript.Engine) error {
	matchers := r.Matchers()
	if len(matchers) > 0 {
		cmd, err := testscript.MatchWithMatchers(matchers)
		if err != nil {
			return errors.Wrap(err, "install matchers")
		}
		if err := engine.Register("match", cmd); err != nil {
			return errors.Wrap(err, "install matchers")
		}
	}
	for _, name := range r.Names() {
		e, ok := r.Get(name)
		if !ok {
			continue
		}
		if err := e.Install(engine); err != nil {
			return errors.Wrapf(err, "install extension %q", name)
		}
	}
	return nil
}
