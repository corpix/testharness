// Package matchdata embeds match scripts shared by the Go and VM suites.
package matchdata

import "embed"

// Files contains standalone scripts that exercise the match command's
// composition with jq, capture, iter, and gRPC.
//
//go:embed *.txtar
var Files embed.FS
