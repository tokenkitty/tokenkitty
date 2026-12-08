package alerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tokenkitty/tokenkitty/internal/id"
	"github.com/tokenkitty/tokenkitty/pricing"
	"github.com/tokenkitty/tokenkitty/server/internal/notify"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

func TestFormat(t *testing.T) {
	for in, want := range map[string]string{"0": "$0.00", "12.5": "$12.50", "1234.567": "$1,234.57", "1000000": "$1,000,000.00", "x": "$x"} {
		if got := usd(in); got != want {
			t.Errorf("usd(%s) = %s, want %s", in, got, want)
		}
	}
	for in, want := range map[int64]string{950: "950", 12_300: "12.3K", 4_000_000: "4M", 1_250_000_000: "1.2B"} {
		if got := compact(in); got != want {
			t.Errorf("compact(%d) = %s, want %s", in, got, want)
		}
	}
}

func TestBudgetWording(t *testing.T) {
	st := store.BudgetStatus{Period: store.Period{Key: "2026-12-07", From: "2026-12-07", To: "2026-12-07"}, SpentUSD: "63.100000", Percent: 105.2}
	person := store.Budget{ID: "b", Scope: store.ScopePerson, ScopeID: "p", ScopeLabel: "Ana Silva", Period: store.PeriodDay, AmountUSD: "60.00"}
	c := budgetClaim(person, st, 100, "Acme")
	if c.Title != "Ana Silva reached 100% of their daily budget" || c.Text != "$63.10 of $60.00 spent on 2026-12-07 (105.2%)." {
		t.Errorf("person: %q %q", c.Title, c.Text)
	}
	team := store.Budget{ID: "b", Scope: store.ScopeTeam, ScopeLabel: "Web", Period: store.PeriodWeek, AmountUSD: "900.00"}
	st.Period.Key = "2026-W50"
	if c := budgetClaim(team, st, 80, "Acme"); c.Title != "Web reached 80% of its weekly budget" || !strings.HasPrefix(c.Text, "$63.10 of $900.00 spent in 2026-W50") {
		t.Errorf("team: %q %q", c.Title, c.Text)
	}
}

// sender records deliveries; channels in fail answer with an error.
type sender struct {
	got  map[string][]notify.Message
	fail map[string]bool
}

func (s *sender) Send(_ context.Context, ch string, m notify.Message) error {
	if s.fail[ch] {
		return errors.New("the receiver answered 503")
	}
	s.got[ch] = append(s.got[ch], m)
	return nil
}

func (s *sender) titles(ch string) []string {
	var out []string
	for _, m := range s.got[ch] {
		out = append(out, m.Title)
	}
	return out
}

func testStore(t *testing.T) (*store.Store, *pgxpool.Pool, string) {
	t.Helper()
	url := os.Getenv("TOKENKITTY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TOKENKITTY_TEST_DATABASE_URL not set")
	}
	if err := store.MigrateDown(url); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateUp(url); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	org, _, err := store.EnsureOrg(ctx, db, "Acme", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	return store.New(db, org.ID, pricing.Default()), db, org.ID
}

// TestBudgetAlerts is the M4.1 acceptance: simulated spend crosses each
// threshold, each alert fires exactly once, and a new period starts over.
func TestBudgetAlerts(t *testing.T) {
	st, db, org := testStore(t)
	ctx := context.Background()
	str := func(v string) *string { return &v }
	leads, _ := st.CreateChannel(ctx, "", "slack", "Leads", []byte("sealed"), "")
	ops, _ := st.CreateChannel(ctx, "", "webhook", "Ops", []byte("sealed"), "")
	actor := id.New()
	if _, err := db.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value) VALUES ($1, $2, 'device', 'dev')`, actor, org); err != nil {
		t.Fatal(err)
	}
	n := 0
	spend := func(day, cost string) {
		t.Helper()
		n++
		if _, err := db.Exec(ctx, `INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode, event_count, cost_estimated_usd, estimated_event_count)
			VALUES ($1, $2, 'claude_code_local', 'claude_code', 'local', $3, '', $4, 'api', 1, $5, 1)`, org, day, actor, fmt.Sprint("m", n), cost); err != nil {
			t.Fatal(err)
		}
	}
	monthly, err := st.CreateBudget(ctx, "", store.BudgetInput{Scope: str(store.ScopeOrg), Period: str(store.PeriodMonth), AmountUSD: str("100"),
		Channels: []string{leads.ID, ops.ID}})
	if err != nil {
		t.Fatal(err)
	}

	snd := &sender{got: map[string][]notify.Message{}, fail: map[string]bool{}}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	job := &Job{Store: st, Sender: snd, Logger: slog.New(slog.DiscardHandler), Now: func() time.Time { return now }}
	run := func() {
		t.Helper()
		if err := job.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}

	steps := []struct {
		day, cost string
		want      []string // titles Leads has received so far
	}{
		{"2026-12-01", "30", nil},
		{"2026-12-03", "25", []string{"Acme reached 50% of its monthly budget"}},
		{"2026-12-04", "0", []string{"Acme reached 50% of its monthly budget"}}, // nothing new: no repeat
		{"2026-12-05", "30", []string{"Acme reached 50% of its monthly budget", "Acme reached 80% of its monthly budget"}},
		{"2026-12-05", "40", []string{"Acme reached 50% of its monthly budget", "Acme reached 80% of its monthly budget", "Acme reached 100% of its monthly budget"}},
		{"2026-12-05", "100", []string{"Acme reached 50% of its monthly budget", "Acme reached 80% of its monthly budget", "Acme reached 100% of its monthly budget"}},
	}
	for i, s := range steps {
		spend(s.day, s.cost)
		run()
		run() // a second run in the same period sends nothing new
		if got := snd.titles(leads.ID); !slices.Equal(got, s.want) {
			t.Fatalf("step %d: %q, want %q", i, got, s.want)
		}
	}
	if !slices.Equal(snd.titles(ops.ID), snd.titles(leads.ID)) {
		t.Error("every channel gets every alert")
	}
	m := snd.got[leads.ID][1]
	if m.Event != store.AlertBudget || m.Text != "$85.00 of $100.00 spent in 2026-12 (85%)." ||
		m.Data["period_key"] != "2026-12" || m.Data["threshold"] != float64(80) || m.Data["budget_id"] != monthly.ID {
		t.Errorf("80%% alert %+v", m)
	}

	// rollover: January starts at zero, and its thresholds fire again
	now = time.Date(2027, 1, 2, 9, 0, 0, 0, time.UTC)
	run()
	if len(snd.got[leads.ID]) != 3 {
		t.Fatalf("new month with no spend: %q", snd.titles(leads.ID))
	}
	spend("2027-01-01", "55")
	run()
	run()
	if got := snd.titles(leads.ID); len(got) != 4 || got[3] != "Acme reached 50% of its monthly budget" || snd.got[leads.ID][3].Data["period_key"] != "2027-01" {
		t.Fatalf("after rollover %q", got)
	}

	// a jump past every threshold at once sends only the highest
	daily, _ := st.CreateBudget(ctx, "", store.BudgetInput{Scope: str(store.ScopeOrg), Period: str(store.PeriodDay), AmountUSD: str("10"), Channels: []string{leads.ID}})
	spend("2027-01-02", "12")
	run()
	run()
	if got := snd.titles(leads.ID); len(got) != 5 || got[4] != "Acme reached 100% of its daily budget" {
		t.Fatalf("jump %q", got)
	}
	hist, _ := st.ListAlerts(ctx, 0)
	statuses := map[int]string{}
	for _, a := range hist {
		if a.RefID == daily.ID {
			statuses[a.Threshold] = a.Status
		}
	}
	if statuses[50] != store.AlertSuperseded || statuses[80] != store.AlertSuperseded || statuses[100] != store.AlertSent {
		t.Errorf("jump history %v", statuses)
	}
	// next day: the daily budget starts over
	now = time.Date(2027, 1, 3, 9, 0, 0, 0, time.UTC)
	spend("2027-01-03", "5")
	run()
	if got := snd.titles(leads.ID); len(got) != 6 || got[5] != "Acme reached 50% of its daily budget" {
		t.Fatalf("next day %q", got)
	}
}

// TestRetry: a failing channel is retried alone, and gives up after MaxAttempts.
func TestRetry(t *testing.T) {
	st, db, org := testStore(t)
	ctx := context.Background()
	str := func(v string) *string { return &v }
	leads, _ := st.CreateChannel(ctx, "", "slack", "Leads", []byte("sealed"), "")
	ops, _ := st.CreateChannel(ctx, "", "webhook", "Ops", []byte("sealed"), "")
	actor := id.New()
	_, _ = db.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value) VALUES ($1, $2, 'device', 'dev')`, actor, org)
	_, _ = db.Exec(ctx, `INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode, event_count, cost_estimated_usd, estimated_event_count)
		VALUES ($1, '2026-12-05', 'claude_code_local', 'claude_code', 'local', $2, '', 'm', 'api', 1, 6, 1)`, org, actor)
	if _, err := st.CreateBudget(ctx, "", store.BudgetInput{Scope: str(store.ScopeOrg), Period: str(store.PeriodDay), AmountUSD: str("10"), Channels: []string{leads.ID, ops.ID}}); err != nil {
		t.Fatal(err)
	}

	snd := &sender{got: map[string][]notify.Message{}, fail: map[string]bool{ops.ID: true}}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	job := &Job{Store: st, Sender: snd, Logger: slog.New(slog.DiscardHandler), Now: func() time.Time { return now }}
	_ = job.Run(ctx)
	hist, _ := st.ListAlerts(ctx, 0)
	if len(hist) != 1 || hist[0].Status != store.AlertFailed || !slices.Equal(hist[0].Channels, []string{ops.ID}) || hist[0].LastError != "the receiver answered 503" {
		t.Fatalf("after failure %+v", hist)
	}
	snd.fail[ops.ID] = false
	now = now.Add(15 * time.Minute)
	_ = job.Run(ctx)
	if len(snd.got[leads.ID]) != 1 || len(snd.got[ops.ID]) != 1 {
		t.Errorf("retry: leads %d, ops %d", len(snd.got[leads.ID]), len(snd.got[ops.ID]))
	}
	hist, _ = st.ListAlerts(ctx, 0)
	if hist[0].Status != store.AlertSent || hist[0].Attempts != 2 || hist[0].LastError != "" {
		t.Errorf("after retry %+v", hist[0])
	}

	// a channel that keeps failing stops after MaxAttempts
	_, _ = db.Exec(ctx, `UPDATE alert_events SET status = 'failed', pending_channels = $1, attempts = 0`, `["`+ops.ID+`"]`)
	snd.fail[ops.ID] = true
	for range MaxAttempts + 2 {
		now = now.Add(15 * time.Minute)
		_ = job.Run(ctx)
	}
	hist, _ = st.ListAlerts(ctx, 0)
	if hist[0].Attempts != MaxAttempts || hist[0].Status != store.AlertFailed {
		t.Errorf("gave up %+v", hist[0])
	}
	// a deleted channel is skipped
	_, _ = db.Exec(ctx, `UPDATE alert_events SET attempts = 0, pending_channels = $1`, `["`+id.New()+`"]`)
	snd.fail = map[string]bool{}
	missing := &Job{Store: st, Sender: missingSender{}, Logger: slog.New(slog.DiscardHandler), Now: func() time.Time { return now }}
	_ = missing.Run(ctx)
	if hist, _ = st.ListAlerts(ctx, 0); hist[0].Status != store.AlertSent {
		t.Errorf("deleted channel %+v", hist[0])
	}
}

type missingSender struct{}

func (missingSender) Send(context.Context, string, notify.Message) error { return store.ErrNotFound }

func TestRunawayAlerts(t *testing.T) {
	st, db, org := testStore(t)
	ctx := context.Background()
	ch, _ := st.CreateChannel(ctx, "", "slack", "Leads", []byte("sealed"), "")
	snd := &sender{got: map[string][]notify.Message{}, fail: map[string]bool{}}
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	job := &Job{Store: st, Sender: snd, Logger: slog.New(slog.DiscardHandler), Now: func() time.Time { return now }, BaseURL: "https://tk.example"}

	actor := id.New()
	_, _ = db.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value) VALUES ($1, $2, 'device', 'dev')`, actor, org)
	_, _ = db.Exec(ctx, `INSERT INTO sessions (org_id, source, session_id, tool, actor_id, repo, first_seen_at, last_seen_at, total_tokens, cost_usd)
		VALUES ($1, 'claude_code_local', 's1', 'claude_code', $2, 'github.com/acme/api', $3, $4, 3200000, 62.1)`, org, actor, now.Add(-2*time.Hour), now.Add(-time.Hour))

	// no rule: nothing
	if err := job.Run(ctx); err != nil || len(snd.got) != 0 {
		t.Fatalf("no rule: %v %v", err, snd.got)
	}
	if _, err := st.SetRunawayRule(ctx, "", store.RunawayRule{MaxSessionUSD: "50", Channels: []string{ch.ID}}); err != nil {
		t.Fatal(err)
	}
	_ = job.Run(ctx)
	_ = job.Run(ctx)
	if got := snd.got[ch.ID]; len(got) != 1 ||
		got[0].Link != "https://tk.example/sessions" || got[0].Title != "Runaway session: an unassigned Claude Code session cost $62.10 (limit $50.00 per session)" ||
		got[0].Text != "Session in github.com/acme/api, active 2026-12-05 10:00 to 11:00 UTC: 3.2M tokens, $62.10. Session cost is before reconciliation with vendor billing." {
		t.Fatalf("runaway %+v", got)
	}
	// the session grows: still one alert per session
	_, _ = db.Exec(ctx, `UPDATE sessions SET cost_usd = 99, last_seen_at = $1`, now)
	_ = job.Run(ctx)
	if len(snd.got[ch.ID]) != 1 {
		t.Errorf("repeat: %d", len(snd.got[ch.ID]))
	}
}
