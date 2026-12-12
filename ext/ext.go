// Package ext defines the extension contract of the standard toolbox and the
// registry that maintains named extensions for a distribution. An extension
// has a name and installs its script commands and conditions on an engine;
// an extension may accept options, which reconfigure it after construction.
//
// Standard extensions are builtins: their packages register a builder with
// [Register] or [RegisterWithOptions] from init, and [BuildRegistry] builds the toolbox from the
// standard configuration sections. The registry maintains named extensions
// for a distribution. Registration is configuration: a distribution
// populates the registry before the application materializes its engine,
// and the engine is built from a frozen registry exactly once.
package ext

import (
	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testscript"
)

var (
	// ErrNotFound reports that no extension is registered under the name.
	ErrNotFound = errors.New("extension not found")

	// ErrNotConfigurable reports that an extension does not accept options.
	ErrNotConfigurable = errors.New("extension does not support options")

	// ErrInvalidOption reports that an option does not apply to the
	// extension it was applied to, or that applying it broke the
	// extension's contract.
	ErrInvalidOption = errors.New("option does not apply to the extension")

	// ErrFrozen reports that the registry no longer accepts changes.
	ErrFrozen = errors.New("registry is frozen")
)

// An Extension is a named unit of the toolbox: installing it on an engine
// registers the script commands and conditions it provides.
type Extension interface {
	// Name identifies the extension in the registry and in diagnostics.
	// The name is also the default registration key of the extension's
	// script surface.
	Name() string

	// Install registers the extension's commands and conditions on the
	// engine. Install must not mutate the extension.
	Install(engine *testscript.Engine) error
}

// An Option reconfigures an [Extension]. Options travel as this interface so
// a registry can apply them to any [Configurable] extension; an option
// written for one extension reports [ErrInvalidOption] when applied to
// another.
type Option interface {
	// Apply reconfigures e. Apply must not mutate e when it fails.
	Apply(e Extension) error
}

// A Configurable is an extension that accepts options. With returns a new
// extension carrying the applied options; the caller replaces the registered
// extension only when every option applies. A Configurable must be immutable:
// the registered extension stays valid until the replacement is committed.
type Configurable interface {
	Extension

	// With applies opts to a copy of the extension and returns the result.
	With(opts ...Option) (Extension, error)
}
