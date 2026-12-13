// Package iterdata embeds iter scripts shared by the Go and VM suites.
package iterdata

import "embed"

// Files contains standalone scripts that exercise the iter command's
// composition with jq, capture, and gRPC.
//
//go:embed *.txtar
var Files embed.FS
