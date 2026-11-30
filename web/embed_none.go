//go:build !embedweb

// Package web embeds the built dashboard (web/dist) into the server binary.
// Without the embedweb build tag there is nothing to embed, so tests and
// tools build without running the web build first.
package web

import "io/fs"

// FS returns nil: this binary was built without the dashboard.
func FS() fs.FS { return nil }
