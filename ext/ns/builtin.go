package ns

import (
	"git.tatikoma.dev/corpix/testharness/ext"
)

// The ns package is a standard toolbox builtin: importing it installs its
// builder, and ext.BuildRegistry builds the extension from a Config section. The
// standard configuration keeps this import alive through its ns field.
func init() {
	ext.Register(func(cfg Config) (ext.Extension, error) {
		toolbox, err := New(cfg)
		if err != nil {
			return nil, err
		}
		return toolbox, nil
	})
}
