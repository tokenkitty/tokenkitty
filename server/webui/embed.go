//go:build embedweb

// Package webui embeds the built dashboard into the server binary. Vite builds
// it from web/ into server/webui/dist.
// Build with `-tags embedweb` after `npm run build`; `task build` does both.
package webui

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
