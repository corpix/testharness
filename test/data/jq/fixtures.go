// Package jqdata embeds jq scripts shared by the Go and VM suites.
package jqdata

import "embed"

// Files contains standalone scripts that exercise the jq command.
//
//go:embed *.txtar
var Files embed.FS
