package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

func TestAlertHistory(t *testing.T) {
	s, _ := identityStore(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	ch, err := s.CreateChannel(ctx, "", "email", "Leads", []byte("sealed"), "lead@example.com")
	if err != nil {
		t.Fatal(err)
	}

	claim := AlertClaim{Kind: AlertBudget, RefID: "b1", PeriodKey: "2026-12", Threshold: 80, Title: "Acme reached 80%", Text: "$80.00 of $100.00",
		Data: map[string]any{"percent": 82.5}, Channels: []string{ch.ID}}
	a, ok, err := s.ClaimAlert(ctx, claim, now)
	if err != nil || !ok || a.Status != AlertPending || !slices.Equal(a.Channels, []string{ch.ID}) || a.Title != "Acme reached 80%" || a.Data["percent"] != 82.5 {
		t.Fatalf("claim %+v %v %v", a, ok, err)
	}
	// the same budget, period and threshold is claimed once
	if _, ok, err := s.ClaimAlert(ctx, claim, now.Add(time.Hour)); ok || err != nil {
		t.Errorf("second claim: %v %v", ok, err)
	}
	// a new period is a new alert
	next := claim
	next.PeriodKey = "2027-01"
	if _, ok, _ := s.ClaimAlert(ctx, next, now.Add(time.Hour)); !ok {
		t.Error("new period not claimed")
	}
	quiet, _, _ := s.ClaimAlert(ctx, AlertClaim{Kind: AlertBudget, RefID: "b2", PeriodKey: "2026-12", Threshold: 50, Title: "x"}, now)
	if quiet.Status != AlertNoChannels {
		t.Errorf("no channels: %s", quiet.Status)
	}
	sup, _, _ := s.ClaimAlert(ctx, AlertClaim{Kind: AlertBudget, RefID: "b1", PeriodKey: "2026-12", Threshold: 50, Title: "x", Channels: []string{ch.ID}, Status: AlertSuperseded}, now)
	if sup.Status != AlertSuperseded || len(sup.Channels) != 0 {
		t.Errorf("superseded %+v", sup)
	}

	// a failed delivery is due again until it has been tried 3 times
	if err := s.RecordDelivery(ctx, a.ID, []string{ch.ID}, "Leads: could not send email", now); err != nil {
		t.Fatal(err)
	}
	due, _ := s.DueAlerts(ctx, now.Add(-24*time.Hour), 3)
	if len(due) != 2 || due[0].ID != a.ID || due[0].Status != AlertFailed || due[0].Attempts != 1 || due[0].LastError == "" {
		t.Fatalf("due %+v", due)
	}
	if due, _ := s.DueAlerts(ctx, now.Add(time.Minute), 3); len(due) != 1 {
		t.Errorf("due since: %d", len(due))
	}
	if err := s.RecordDelivery(ctx, a.ID, nil, "", now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordDelivery(ctx, id.New(), nil, "", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown alert: %v", err)
	}

	list, err := s.ListAlerts(ctx, 0)
	if err != nil || len(list) != 4 {
		t.Fatalf("list %d %v", len(list), err)
	}
	if list[0].PeriodKey != "2027-01" {
		t.Errorf("newest first: %+v", list[0])
	}
	for _, x := range list {
		if x.ID == a.ID && (x.Status != AlertSent || x.SentAt == nil || !x.SentAt.Equal(now.Add(time.Minute)) || x.Attempts != 2 || len(x.Channels) != 0) {
			t.Errorf("sent %+v", x)
		}
	}
}

func TestRunawayRule(t *testing.T) {
	s, org := identityStore(t)
	ctx := context.Background()
	if r, err := s.GetRunawayRule(ctx); err != nil || r.Enabled() || r.Channels == nil {
		t.Fatalf("default %+v %v", r, err)
	}
	ch, _ := s.CreateChannel(ctx, "", "email", "Leads", []byte("sealed"), "lead@example.com")
	if _, err := s.SetRunawayRule(ctx, "", RunawayRule{MaxSessionUSD: "50.00", Channels: []string{id.New()}}); !errors.Is(err, ErrNoChannel) {
		t.Errorf("unknown channel: %v", err)
	}
	r, err := s.SetRunawayRule(ctx, "", RunawayRule{MaxSessionUSD: "50.00", MaxTokensPerHour: 2_000_000, Channels: []string{ch.ID}})
	if err != nil || r.MaxSessionUSD != "50.00" || r.MaxTokensPerHour != 2_000_000 || !slices.Equal(r.Channels, []string{ch.ID}) || r.UpdatedAt == nil {
		t.Fatalf("set %+v %v", r, err)
	}

	ana, _ := s.CreatePerson(ctx, "", PersonInput{DisplayName: str("Ana")})
	anaActor, ghost := id.New(), id.New()
	if _, err := s.db.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value, person_id) VALUES ($1, $2, 'device', 'ana', $3), ($4, $2, 'device', 'ghost', NULL)`,
		anaActor, org, ana.ID, ghost); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	session := func(sid, actor string, start time.Time, minutes int, tokens int64, cost string) {
		t.Helper()
		if _, err := s.db.Exec(ctx, `INSERT INTO sessions (org_id, source, session_id, tool, actor_id, repo, first_seen_at, last_seen_at, total_tokens, cost_usd)
			VALUES ($1, 'claude_code_local', $2, 'claude_code', $3, 'github.com/acme/api', $4, $5, $6, $7)`,
			org, sid, actor, start, start.Add(time.Duration(minutes)*time.Minute), tokens, cost); err != nil {
			t.Fatal(err)
		}
	}
	session("expensive", anaActor, now.Add(-3*time.Hour), 120, 900_000, "62.10")
	session("fast", ghost, now.Add(-2*time.Hour), 120, 5_000_000, "20")    // 2.5M tokens per hour
	session("burst", anaActor, now.Add(-time.Hour), 10, 1_500_000, "5")    // counts as one hour: under the rate
	session("old", anaActor, now.Add(-72*time.Hour), 60, 9_000_000, "500") // not active since the window

	got, err := s.RunawaySessions(ctx, r, now.Add(-24*time.Hour))
	if err != nil || len(got) != 2 {
		t.Fatalf("runaway %+v %v", got, err)
	}
	if e := got[0]; e.SessionID != "expensive" || !e.OverCost || e.OverRate || e.Person != "Ana" || e.CostUSD != "62.10" || e.TokensPerHour != 450_000 {
		t.Errorf("expensive %+v", e)
	}
	if f := got[1]; f.SessionID != "fast" || f.OverCost || !f.OverRate || f.Person != "" || f.TokensPerHour != 2_500_000 || f.RefID() != "claude_code_local:fast" {
		t.Errorf("fast %+v", f)
	}
	// alerted sessions are not returned again
	if _, _, err := s.ClaimAlert(ctx, AlertClaim{Kind: AlertRunaway, RefID: got[0].RefID(), PeriodKey: "session", Title: "x"}, now); err != nil {
		t.Fatal(err)
	}
	if again, _ := s.RunawaySessions(ctx, r, now.Add(-24*time.Hour)); len(again) != 1 || again[0].SessionID != "fast" {
		t.Errorf("after alert %+v", again)
	}
	// limits off: nothing is runaway
	if off, _ := s.RunawaySessions(ctx, RunawayRule{}, now.Add(-24*time.Hour)); len(off) != 0 {
		t.Errorf("off %+v", off)
	}

	// deleting a channel takes it off the rule
	if err := s.DeleteChannel(ctx, "", ch.ID); err != nil {
		t.Fatal(err)
	}
	if r, _ := s.GetRunawayRule(ctx); len(r.Channels) != 0 || r.MaxSessionUSD != "50.00" {
		t.Errorf("after channel delete %+v", r)
	}
	if r, _ := s.SetRunawayRule(ctx, "", RunawayRule{}); r.Enabled() {
		t.Errorf("turned off %+v", r)
	}
}
