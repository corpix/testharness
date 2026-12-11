package ext

import (
	"reflect"
	"sync"

	"git.tatikoma.dev/corpix/atlas/errors"
)

// The standard toolbox builders, keyed by the configuration section type
// each claims. Extension packages register from their init functions, which
// all run before any use of the toolbox; the mutex keeps later registrations
// — test packages, embedding hosts — safe against concurrent Toolbox calls.
var (
	buildersMu sync.RWMutex
	builders   = map[reflect.Type]func(section any) (Extension, error){}
)

// RegisterBuiltin installs how the standard toolbox builds an extension from
// a configuration section of type S. Standard extension packages call it
// from init: importing the package installs its builder, and Toolbox builds
// the extension from the matching section. Registering a builder for an
// already claimed section type is a defect and panics.
func RegisterBuiltin[S any](build func(S) (Extension, error)) {
	var claim S
	key := reflect.TypeFor[S]()
	buildersMu.Lock()
	defer buildersMu.Unlock()
	if _, dup := builders[key]; dup {
		panic(errors.Errorf("register builtin for section %T: already registered", claim))
	}
	builders[key] = func(section any) (Extension, error) {
		cfg, ok := section.(S)
		if !ok {
			// Unreachable: Toolbox dispatches on the section's type.
			return nil, errors.Errorf("builtin section is %T, want %T", section, claim)
		}
		return build(cfg)
	}
}

// Toolbox builds the standard toolbox on a fresh registry from the standard
// configuration sections: each section is handed to the builder registered
// for its type, and the built extension is registered under its name.
// Sections are passed by value. A section with no registered builder, or a
// name claimed twice, is an error; the registry is returned only when every
// section was built.
func Toolbox(sections ...any) (*Registry, error) {
	reg := NewRegistry()
	buildersMu.RLock()
	defer buildersMu.RUnlock()
	for _, section := range sections {
		build, ok := builders[reflect.TypeOf(section)]
		if !ok {
			return nil, errors.Errorf("toolbox: no standard extension claims section %T", section)
		}
		e, err := build(section)
		if err != nil {
			return nil, err
		}
		if e == nil {
			return nil, errors.Errorf("toolbox: section %T produced no extension", section)
		}
		if _, dup := reg.Get(e.Name()); dup {
			return nil, errors.Errorf("toolbox: duplicate %q configuration section", e.Name())
		}
		reg.MustRegister(e)
	}
	return reg, nil
}
