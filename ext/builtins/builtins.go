// Package builtins initializes the standard toolbox: it builds each standard
// extension from its configuration section and registers it on a fresh
// registry. It is the one place that knows the standard extensions'
// construction; distributions call it — normally through
// testharness.New — and register their own extensions on the result.
package builtins

import (
	"git.tatikoma.dev/corpix/atlas/errors"
	"git.tatikoma.dev/corpix/testharness/ext"
	"git.tatikoma.dev/corpix/testharness/ext/ns"
)

// Toolbox builds the standard toolbox on a fresh registry from the standard
// configuration sections. A section no standard extension claims, or a
// section claimed twice, is an error; the registry is returned only when
// every extension was built.
func Toolbox(sections ...any) (*ext.Registry, error) {
	reg := ext.NewRegistry()
	for _, section := range sections {
		switch cfg := section.(type) {
		case ns.Config:
			if _, dup := reg.Get(ns.Name); dup {
				return nil, errors.Errorf("builtins: duplicate %s configuration section", ns.Name)
			}
			toolbox, err := ns.New(cfg)
			if err != nil {
				return nil, err
			}
			reg.MustRegister(toolbox)
		default:
			return nil, errors.Errorf("builtins: no standard extension claims section %T", section)
		}
	}
	return reg, nil
}
