// This file only keeps Go tooling out of web/ (and web/node_modules, where some
// npm packages ship Go code): `go test ./...` from the repository root skips a
// directory with its own go.mod. The dashboard is a Vite app, not Go code.
module github.com/tokenkitty/tokenkitty/web

go 1.25.11
