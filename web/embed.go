//go:build embedweb

// Package web embeds the built dashboard (web/dist) into the server binary.
// Build with `-tags embedweb` after `npm run build`; `task build` does both.
package web

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// FS returns the built dashboard files.
func FS() fs.FS {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return sub
}
