package ext

import (
	"reflect"
	"sync"

	"git.tatikoma.dev/corpix/atlas/errors"
)

// Builders are keyed by the configuration section type they claim.
var (
	buildersMu sync.RWMutex
	builders   = map[reflect.Type]builder{
		sectionType(buildNS):   sectionBuilder(buildNS),
		sectionType(buildGRPC): sectionBuilder(buildGRPC),
	}
)

// BuildOptions supplies shared inputs to registered builders.
type BuildOptions struct {
	// ConfigDirectory is the directory of the loaded configuration file.
	// An empty directory leaves path resolution to the builder's defaults.
	ConfigDirectory string
}

// Register installs a builder for configuration sections of type S.
// Registering another builder for S panics.
func Register[S any](build func(S) (Extension, error)) {
	RegisterWithOptions(func(section S, _ BuildOptions) (Extension, error) {
		return build(section)
	})
}

// RegisterWithOptions installs a builder that also accepts shared build
// options. Registering another builder for S panics.
func RegisterWithOptions[S any](build func(S, BuildOptions) (Extension, error)) {
	var claim S
	key := reflect.TypeFor[S]()
	buildersMu.Lock()
	defer buildersMu.Unlock()
	if _, dup := builders[key]; dup {
		panic(errors.Errorf("register builtin for section %T: already registered", claim))
	}
	builders[key] = sectionBuilder(build)
}

type builder func(any, BuildOptions) (Extension, error)

func sectionType[S any](func(S, BuildOptions) (Extension, error)) reflect.Type {
	return reflect.TypeFor[S]()
}

func sectionBuilder[S any](build func(S, BuildOptions) (Extension, error)) builder {
	return func(section any, opts BuildOptions) (Extension, error) {
		cfg, ok := section.(S)
		if !ok {
			// BuildRegistry dispatches on the section's type.
			var expected S
			return nil, errors.Errorf("builtin section is %T, want %T", section, expected)
		}
		return build(cfg, opts)
	}
}

// Toolbox builds a registry with default build options.
func Toolbox(sections ...any) (*Registry, error) {
	return BuildRegistry(BuildOptions{}, sections...)
}

// BuildRegistry passes each configuration section and the shared options to
// the builder registered for the section's type. The resulting extensions
// are registered by name. An unclaimed section or duplicate name is an error.
func BuildRegistry(opts BuildOptions, sections ...any) (*Registry, error) {
	reg := NewRegistry()
	buildersMu.RLock()
	defer buildersMu.RUnlock()
	for _, section := range sections {
		build, ok := builders[reflect.TypeOf(section)]
		if !ok {
			return nil, errors.Errorf("toolbox: no standard extension claims section %T", section)
		}
		e, err := build(section, opts)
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
