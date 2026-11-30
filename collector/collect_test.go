package collector

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

const fixtureRoot = "../fixtures/claude_code"

func fixtureEnv() sources.Env {
	return sources.Env{
		Home: filepath.Join(fixtureRoot, "no-home"),
		Getenv: func(k string) string {
			if k == "CLAUDE_CONFIG_DIR" {
				return fixtureRoot
			}
			return ""
		},
	}
}

func sum(events []event.UsageEvent) event.Tokens {
	var t event.Tokens
	for _, e := range events {
		t.Input += e.Tokens.Input
		t.Output += e.Tokens.Output
		t.CacheRead += e.Tokens.CacheRead
		t.CacheWrite += e.Tokens.CacheWrite
		t.CacheWrite1h += e.Tokens.CacheWrite1h
		t.Reasoning += e.Tokens.Reasoning
	}
	return t
}

// TestCollectMatchesGolden checks that collecting everything gives the same
// events and totals as the Claude Code source's golden file.
func TestCollectMatchesGolden(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(fixtureRoot, "golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var golden []event.UsageEvent
	if err := json.Unmarshal(b, &golden); err != nil {
		t.Fatal(err)
	}

	got, err := Collect(context.Background(), fixtureEnv(), Sources("0.0.0-test"), time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != len(golden) {
		t.Fatalf("collected %d events, golden has %d", len(got), len(golden))
	}
	if sum(got) != sum(golden) {
		t.Errorf("totals differ:\n got %+v\nwant %+v", sum(got), sum(golden))
	}
}

func TestCollectSince(t *testing.T) {
	ctx := context.Background()
	at := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	tests := []struct {
		since string
		want  int
	}{
		{"2026-11-27T00:00:00Z", 5},
		{"2026-11-27T08:00:20Z", 4}, // inclusive: the subagent call at exactly 08:00:20 counts
		// message B was copied into a later session at 08:30; it keeps its
		// original 08:01 time, so it is not counted after 08:02
		{"2026-11-27T08:02:00Z", 2},
		{"2026-11-28T00:00:00Z", 0},
	}
	for _, tt := range tests {
		got, err := Collect(ctx, fixtureEnv(), Sources("0.0.0-test"), at(tt.since))
		if err != nil {
			t.Fatal(err)
		}
		if len(got) != tt.want {
			t.Errorf("since %s: %d events, want %d", tt.since, len(got), tt.want)
		}
	}
}
