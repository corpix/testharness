// Package capturedata embeds capture scripts shared by the Go and VM suites.
package capturedata

import "embed"

// Files contains standalone scripts that exercise the capture command's
// composition with jq, gRPC, and background operations.
//
//go:embed *.txtar
var Files embed.FS
