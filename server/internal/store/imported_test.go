package store

import (
	"context"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// imported builds an Anthropic API event for one day and actor.
func imported(id string, day time.Time, cost string, actor event.Actor) event.ImportedEvent {
	c, err := event.ParseMoney(cost)
	if err != nil {
		panic(err)
	}
	return event.ImportedEvent{
		UsageEvent: event.UsageEvent{
			EventID:         event.TurnID(event.SourceAnthropicAPI, id),
			Source:          event.SourceAnthropicAPI,
			Tool:            event.ToolClaudeCode,
			Origin:          event.OriginAPI,
			Granularity:     event.GranularityDaily,
			OccurredAt:      day,
			Model:           "claude-sonnet-5",
			Provider:        event.ProviderAnthropic,
			Tokens:          event.Tokens{Input: 1000, Output: 100},
			Requests:        10,
			CostReportedUSD: &c,
			BillingMode:     event.BillingAPI,
		},
		Actor: actor,
	}
}

func TestIngestImportedActors(t *testing.T) {
	s, _, _ := ingestStore(t, "UTC") // people a@example.com and b@example.com exist, with devices
	ctx := context.Background()
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)

	res, err := s.IngestImported(ctx, []event.ImportedEvent{
		imported("1", day, "1", event.Actor{Email: "a@example.com"}),
		imported("2", day, "1", event.Actor{Email: "a@example.com"}), // same actor again
		imported("3", day, "1", event.Actor{Email: "new@example.com"}),
		imported("4", day, "1", event.Actor{ExternalID: "user_9", Kind: event.ActorVendorUser}),
		imported("5", day, "1", event.Actor{ExternalID: "apikey_7", Kind: event.ActorAPIKey}),
		imported("6", day, "1", event.Actor{}),
		imported("7", day, "1", event.Actor{Email: "Upper@Example.com"}), // must be lowercase: rejected
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Accepted != 6 || res.Rejected != 1 {
		t.Fatalf("result %+v", res)
	}

	rows, err := s.db.Query(ctx, `SELECT a.kind, a.value, coalesce(p.primary_email, '') FROM actors a LEFT JOIN people p ON p.id = a.person_id
		WHERE a.kind <> 'device' ORDER BY a.kind, a.value`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var kind, value, person string
		if err := rows.Scan(&kind, &value, &person); err != nil {
			t.Fatal(err)
		}
		got = append(got, kind+" "+value+" -> "+person)
	}
	want := []string{
		"api_key anthropic_api:apikey_7 -> ",
		"email a@example.com -> a@example.com", // auto-linked to the person with that email (D13)
		"email new@example.com -> ",            // no such person: unassigned
		"unknown unknown:anthropic_api -> ",
		"vendor_user anthropic_api:user_9 -> ",
	}
	if len(got) != len(want) {
		t.Fatalf("actors\n%v\nwant\n%v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("actor %d: %q, want %q", i, got[i], want[i])
		}
	}

	// an admin's mapping is never overridden by a later import
	if _, err := s.db.Exec(ctx, `UPDATE actors SET person_id = (SELECT id FROM people WHERE primary_email = 'b@example.com') WHERE value = 'a@example.com'`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.IngestImported(ctx, []event.ImportedEvent{imported("8", day, "1", event.Actor{Email: "a@example.com"})}); err != nil {
		t.Fatal(err)
	}
	var mapped string
	if err := s.db.QueryRow(ctx, `SELECT p.primary_email FROM actors a JOIN people p ON p.id = a.person_id WHERE a.value = 'a@example.com'`).Scan(&mapped); err != nil || mapped != "b@example.com" {
		t.Errorf("mapping after re-import: %q %v", mapped, err)
	}
	checkRollups(t, s)
}

// TestIngestImportedCorrections: a vendor's re-fetch replaces the stored
// numbers, even when they go down, and the rollups follow.
func TestIngestImportedCorrections(t *testing.T) {
	s, _, _ := ingestStore(t, "UTC")
	ctx := context.Background()
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	ana := event.Actor{Email: "a@example.com"}

	steps := []struct {
		cost      string
		accepted  int
		dupes     int
		wantDaily string
	}{
		{"10", 1, 0, "10.000000"},
		{"10", 0, 1, "10.000000"}, // same numbers: a duplicate
		{"8.5", 1, 0, "8.500000"}, // corrected down: replaced, not merged
	}
	for i, st := range steps {
		res, err := s.IngestImported(ctx, []event.ImportedEvent{imported("x", day, st.cost, ana)})
		if err != nil {
			t.Fatal(err)
		}
		if res.Accepted != st.accepted || res.Duplicates != st.dupes {
			t.Errorf("step %d: %+v", i, res)
		}
		var daily string
		if err := s.db.QueryRow(ctx, `SELECT cost_reported_usd::text FROM usage_daily`).Scan(&daily); err != nil || daily != st.wantDaily {
			t.Errorf("step %d: daily cost %q %v, want %s", i, daily, err, st.wantDaily)
		}
	}
	checkRollups(t, s)
}

// TestImportedAndLocalCountedOnce: the same person's local Claude Code usage
// and the vendor's bill for the same day count once, at the vendor's price (D6).
func TestImportedAndLocalCountedOnce(t *testing.T) {
	s, dev, _ := ingestStore(t, "UTC")
	ctx := context.Background()
	at := time.Date(2026, 11, 20, 10, 0, 0, 0, time.UTC)

	local := usage("m1", "s1", at, "claude-sonnet-5", event.Tokens{Input: 500_000, Output: 50_000})
	if _, err := s.Ingest(ctx, dev, []event.UsageEvent{local}); err != nil {
		t.Fatal(err)
	}
	filter := Filter{From: "2026-11-20", To: "2026-11-20"}
	before, err := s.Summary(ctx, filter)
	if err != nil {
		t.Fatal(err)
	}
	if before.CostRealUSD == "0.000000" {
		t.Fatal("local usage has no estimated cost")
	}

	// the device belongs to a@example.com; the vendor bills the same person
	day := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	if _, err := s.IngestImported(ctx, []event.ImportedEvent{imported("bill", day, "3.25", event.Actor{Email: "a@example.com"})}); err != nil {
		t.Fatal(err)
	}
	after, err := s.Summary(ctx, filter)
	if err != nil {
		t.Fatal(err)
	}
	if after.CostRealUSD != "3.250000" {
		t.Errorf("real cost %s, want 3.25 (the vendor's bill replaces the local estimate %s, not added to it)", after.CostRealUSD, before.CostRealUSD)
	}
}
