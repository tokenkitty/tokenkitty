// Package sources defines the interface every usage source implements.
package sources

import (
	"context"

	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// Env is what a source may know about the machine. Tests pass a fake Env so
// they never touch the real home directory.
type Env struct {
	// Home is the user's home directory.
	Home string
	// Getenv reads an environment variable.
	Getenv func(key string) string
}

// Cursor records how far a file has been read, so a rescan only reads new data.
type Cursor struct {
	// Offset is the byte offset just past the last complete line read.
	Offset int64 `json:"offset"`
}

// Source reads usage events from one AI coding tool's local data.
type Source interface {
	// Name is the event source, e.g. "claude_code_local".
	Name() event.Source

	// Detect returns the files this source can read on this machine.
	Detect(env Env) ([]string, error)

	// Read returns the events in path after cursor, and the cursor to use next time.
	// It reads only complete lines and never returns content fields.
	Read(ctx context.Context, path string, cursor Cursor) ([]event.UsageEvent, Cursor, error)

	// Dedupe merges events that share an event_id, such as copies of one turn
	// found in several files, using the source's own rules.
	Dedupe(events []event.UsageEvent) []event.UsageEvent
}
