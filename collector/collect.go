package collector

import (
	"context"
	"fmt"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/collector/sources/antigravity"
	"github.com/tokenkitty/tokenkitty/collector/sources/claudecode"
	"github.com/tokenkitty/tokenkitty/collector/sources/codex"
	"github.com/tokenkitty/tokenkitty/collector/sources/opencode"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// Sources returns every source the collector supports.
func Sources(collectorVersion string) []sources.Source {
	return []sources.Source{
		&claudecode.Source{CollectorVersion: collectorVersion},
		&codex.Source{CollectorVersion: collectorVersion},
		&antigravity.Source{CollectorVersion: collectorVersion},
		&opencode.Source{CollectorVersion: collectorVersion},
	}
}

// Collect reads every file each source detects, merges duplicates, and returns
// the events that occurred at or after since (all events if since is zero).
func Collect(ctx context.Context, env sources.Env, srcs []sources.Source, since time.Time) ([]event.UsageEvent, error) {
	var out []event.UsageEvent
	for _, src := range srcs {
		files, err := src.Detect(env)
		if err != nil {
			return nil, fmt.Errorf("%s: detect: %w", src.Name(), err)
		}
		var events []event.UsageEvent
		for _, f := range files {
			evs, _, err := src.Read(ctx, f, sources.Cursor{})
			if err != nil {
				return nil, fmt.Errorf("%s: %w", src.Name(), err)
			}
			events = append(events, evs...)
		}
		// merge across files before filtering, so a later copy of an old turn
		// keeps its original time and is filtered like the original
		for _, e := range src.Dedupe(events) {
			if !e.OccurredAt.Before(since) {
				out = append(out, e)
			}
		}
	}
	return out, nil
}
