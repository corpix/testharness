// Package grpcdata embeds gRPC scripts shared by the Go and VM suites.
package grpcdata

import "embed"

// Files contains standalone scripts that run against local synthetic services.
//
//go:embed *.txtar
var Files embed.FS
