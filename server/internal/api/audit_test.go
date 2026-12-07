package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

type fakeAudit struct {
	limit  int
	before int64
}

func (f *fakeAudit) ListAudit(_ context.Context, limit int, before int64) ([]store.AuditEntry, error) {
	f.limit, f.before = limit, before
	at := time.Date(2026, 12, 7, 10, 0, 0, 0, time.UTC)
	return []store.AuditEntry{
		{ID: 9, At: at, UserEmail: "admin@example.com", Action: "budget.create", Details: map[string]any{"budget_id": "b1"}},
		{ID: 8, At: at, Action: "auth.login_failed", Details: map[string]any{"email": "x@example.com"}},
	}, nil
}

func TestAuditEndpoint(t *testing.T) {
	f := &fakeAudit{}
	u := newFakeUsers()
	u.sessions[auth.Hash(adminToken)] = "admin@example.com"
	u.sessions[auth.Hash("tk_ses_viewer")] = "oidc@example.com"
	h := NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil }, Users: u, Audit: f})

	rec := getAs(h, adminToken, "/api/v1/audit?limit=2&before=20")
	var body struct {
		Entries    []map[string]any `json:"entries"`
		NextBefore *int64           `json:"next_before"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if f.limit != 2 || f.before != 20 || len(body.Entries) != 2 || body.NextBefore == nil || *body.NextBefore != 8 {
		t.Errorf("paging: %+v %d %d", body, f.limit, f.before)
	}
	if body.Entries[0]["user"] != "admin@example.com" || body.Entries[1]["user"] != nil || body.Entries[0]["at"] != "2026-12-07T10:00:00Z" {
		t.Errorf("entries %v", body.Entries)
	}
	// a full page has a next page; a short one does not
	if rec := getAs(h, adminToken, "/api/v1/audit"); !strings.Contains(rec.Body.String(), `"next_before":null`) || f.limit != 100 {
		t.Errorf("default page: %s %d", rec.Body, f.limit)
	}
	if rec := getAs(h, "tk_ses_viewer", "/api/v1/audit"); rec.Code != 403 {
		t.Errorf("viewer: %d", rec.Code)
	}
	for _, q := range []string{"limit=0", "limit=501", "before=0", "before=x"} {
		if rec := getAs(h, adminToken, "/api/v1/audit?"+q); rec.Code != 400 {
			t.Errorf("%s: %d", q, rec.Code)
		}
	}
}

// TestIngestRefusesOldEvents: raw events older than the retention window are
// refused, because their raw copies are gone and they could be counted twice.
func TestIngestRefusesOldEvents(t *testing.T) {
	f := &fakeIngest{}
	h := NewHandler(Options{
		Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil },
		Devices:      &fakeDevices{devices: map[string]store.Device{auth.Hash(ingestToken): {ID: "dev-1", ActorID: "actor-1"}}},
		Ingest:       f,
		RawRetention: 90 * 24 * time.Hour,
	})
	recent := testEvent("recent")
	recent["occurred_at"] = time.Now().Add(-24 * time.Hour).UTC().Format(time.RFC3339)
	old := testEvent("old")
	old["event_id"] = event.LocalID(event.SourceClaudeCodeLocal, "old", "req")
	old["occurred_at"] = time.Now().AddDate(0, 0, -100).UTC().Format(time.RFC3339)
	rec := sendEvents(h, ingestToken, eventsBody(recent, old), false)
	var resp struct {
		Rejected []struct {
			Index  int    `json:"index"`
			Reason string `json:"reason"`
		} `json:"rejected"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &resp)
	if rec.Code != 200 || len(f.events) != 1 || len(resp.Rejected) != 1 || resp.Rejected[0].Index != 1 ||
		!strings.Contains(resp.Rejected[0].Reason, "older than the 90 days") {
		t.Errorf("%d %s, stored %d", rec.Code, rec.Body, len(f.events))
	}
}
