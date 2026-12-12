// Package grpcdata embeds the gRPC command fixtures.
package grpcdata

import "embed"

// Files contains scripts exercised against local synthetic services.
//
//go:embed *.txtar
var Files embed.FS
