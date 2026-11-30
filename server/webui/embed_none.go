//go:build !embedweb

// Package webui embeds the built dashboard into the server binary. Vite builds
// it from web/ into server/webui/dist.
// Without the embedweb build tag there is nothing to embed, so tests and
// tools build without running the web build first.
package webui

import "io/fs"

// FS returns nil: this binary was built without the dashboard.
func FS() fs.FS { return nil }
