package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/internal/id"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

func TestMyData(t *testing.T) {
	s, devA, devB := ingestStore(t, "UTC")
	ctx := context.Background()
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	mine := []event.UsageEvent{
		usage("m1", "sess-1", at, "claude-sonnet-4-6", event.Tokens{Input: 100, Output: 20}),
		usage("m2", "sess-1", at.Add(time.Minute), "claude-sonnet-4-6", event.Tokens{Input: 300, Output: 40, CacheRead: 1000}),
	}
	if _, err := s.Ingest(ctx, devA, mine); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ingest(ctx, devB, []event.UsageEvent{usage("other", "sess-9", at, "gpt-5.4", event.Tokens{Input: 5})}); err != nil {
		t.Fatal(err)
	}
	var anaID string
	if err := s.db.QueryRow(ctx, `SELECT id::text FROM people WHERE primary_email = 'a@example.com'`).Scan(&anaID); err != nil {
		t.Fatal(err)
	}

	d, err := s.MyData(ctx, anaID, 10)
	if err != nil {
		t.Fatal(err)
	}
	if d.PrimaryEmail != "a@example.com" || d.Events != 2 || d.FirstEvent == nil || !d.FirstEvent.Equal(at) || !d.LastEvent.Equal(at.Add(time.Minute)) {
		t.Errorf("summary %+v", d)
	}
	if len(d.Actors) != 1 || d.Actors[0].Kind != "device" || d.Actors[0].Value != devA.ID || d.Actors[0].LastUsedOn != "2026-12-05" {
		t.Errorf("actors %+v", d.Actors)
	}
	// newest first, exactly as stored, and only this person's
	if len(d.Recent) != 2 {
		t.Fatalf("recent %+v", d.Recent)
	}
	e := d.Recent[0]
	if e.EventID != mine[1].EventID || e.SessionID != "sess-1" || e.Repo != "github.com/acme/api" || e.Model != "claude-sonnet-4-6" ||
		e.InputTokens != 300 || e.CacheReadTokens != 1000 || e.ActorKind != "device" || e.CollectorVersion != "0.0.0-test" ||
		e.CostReportedUSD != nil || e.CostEstimatedUSD == nil || e.Granularity != "turn" || e.IngestedAt.IsZero() {
		t.Errorf("event %+v", e)
	}
	if d, _ := s.MyData(ctx, anaID, 1); len(d.Recent) != 1 {
		t.Errorf("limit: %d", len(d.Recent))
	}
	if _, err := s.MyData(ctx, id.New(), 10); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown person: %v", err)
	}
}
