// Package e2edata embeds the fixtures carried into the NixOS test VM.
package e2edata

import "embed"

// Files contains the VM suite's txtar fixtures.
//
//go:embed */*.txtar
var Files embed.FS
