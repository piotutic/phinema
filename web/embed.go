// Package web embeds the built web UI into the binary.
package web

import "embed"

// Files holds the static UI under dist/.
//
//go:embed all:dist
var Files embed.FS
