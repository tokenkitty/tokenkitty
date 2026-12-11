package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/internal/id"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

const anaName = "Ana Okafor"

// eraseFixture is a company with two people. Ana (a@example.com) has a device,
// a vendor-API identity on the same day as local usage (so the cost rule that
// counts it once is in play), a GitHub login, a pull request, a personal
// budget and two alerts. Bob (b@example.com) has a device and one alert.
type eraseFixture struct {
	s         *Store
	devA      Device
	anaID     string
	bobID     string
	anaBudget string
}

func newEraseFixture(t *testing.T) eraseFixture {
	t.Helper()
	s, devA, devB := ingestStore(t, "UTC")
	ctx := context.Background()
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	if _, err := s.Ingest(ctx, devA, []event.UsageEvent{
		usage("a1", "sess-1", at, "claude-sonnet-4-6", event.Tokens{Input: 100, Output: 20}),
		usage("a2", "sess-1", at.Add(time.Minute), "claude-sonnet-4-6", event.Tokens{Input: 300, Output: 40}),
		usage("a3", "sess-2", at.Add(time.Hour), "claude-sonnet-4-6", event.Tokens{Input: 50, Output: 10}),
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ingest(ctx, devB, []event.UsageEvent{usage("b1", "sess-9", at, "claude-sonnet-4-6", event.Tokens{Input: 70, Output: 5})}); err != nil {
		t.Fatal(err)
	}
	// vendor-API usage of Ana's email, on the same day and tool as her local usage
	if res, err := s.IngestImported(ctx, []event.ImportedEvent{imported("api-1", at.Truncate(24*time.Hour), "5", event.Actor{Email: "a@example.com"})}); err != nil || res.Accepted != 1 {
		t.Fatalf("import: %+v %v", res, err)
	}

	f := eraseFixture{s: s, devA: devA}
	for _, p := range []struct {
		email string
		into  *string
	}{{"a@example.com", &f.anaID}, {"b@example.com", &f.bobID}} {
		if err := s.db.QueryRow(ctx, `SELECT id::text FROM people WHERE primary_email = $1`, p.email).Scan(p.into); err != nil {
			t.Fatal(err)
		}
	}
	for id, name := range map[string]string{f.anaID: anaName, f.bobID: "Bob Larsen"} {
		if _, err := s.UpdatePerson(ctx, "", id, PersonInput{DisplayName: str(name)}); err != nil {
			t.Fatal(err)
		}
	}
	// a GitHub login linked to Ana, and a pull request she wrote
	if _, err := s.db.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value, person_id) VALUES ($1, $2, 'github_login', 'github:ana-gh', $3)`, id.New(), s.orgID, f.anaID); err != nil {
		t.Fatal(err)
	}
	for n, login := range []string{"ana-gh", "bob-gh"} {
		if _, err := s.db.Exec(ctx, `INSERT INTO pull_requests (org_id, repo, number, author_login, author_email, merged_at) VALUES ($1, 'github.com/acme/api', $2, $3, $4, $5)`,
			s.orgID, n+1, login, login+"@example.com", at); err != nil {
			t.Fatal(err)
		}
	}
	b, err := s.CreateBudget(ctx, "", BudgetInput{Scope: str(ScopePerson), ScopeID: &f.anaID, Period: str("month"), AmountUSD: str("100")})
	if err != nil {
		t.Fatal(err)
	}
	f.anaBudget = b.ID
	for _, c := range []AlertClaim{
		{Kind: AlertRunaway, RefID: string(event.SourceClaudeCodeLocal) + ":sess-1", PeriodKey: "session", Title: "Runaway session: Ana's Claude Code session"},
		{Kind: AlertBudget, RefID: f.anaBudget, PeriodKey: "2026-12", Threshold: 50, Title: "Ana reached 50% of their monthly budget"},
		{Kind: AlertRunaway, RefID: string(event.SourceClaudeCodeLocal) + ":sess-9", PeriodKey: "session", Title: "Runaway session: Bob's Claude Code session"},
	} {
		if _, _, err := s.ClaimAlert(ctx, c, at); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// count runs a query that returns one number.
func (f eraseFixture) count(t *testing.T, q string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := f.s.db.QueryRow(context.Background(), q, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", q, err)
	}
	return n
}

// totals is what the dashboard would add up: usage events counted in the daily
// rollup, and the cost of each person, tool and day counted once (D6).
func (f eraseFixture) totals(t *testing.T) (events int64, cost string) {
	t.Helper()
	events = f.count(t, `SELECT coalesce(sum(event_count), 0) FROM usage_daily`)
	if err := f.s.db.QueryRow(context.Background(), `SELECT coalesce(sum(cost_usd), 0)::numeric(14,6)::text FROM cost_daily_effective`).Scan(&cost); err != nil {
		t.Fatal(err)
	}
	return events, cost
}

func TestErasePersonKeepingTotals(t *testing.T) {
	f := newEraseFixture(t)
	ctx := context.Background()
	eventsBefore, costBefore := f.totals(t)
	if costBefore == "0.000000" {
		t.Fatal("the fixture has no cost")
	}

	// a name that is not exactly hers erases nothing
	for _, wrong := range []string{"", "Bob Larsen", "Ana", "ana okafor"} {
		if _, err := f.s.ErasePerson(ctx, "", f.anaID, EraseOptions{ConfirmName: wrong}); !errors.Is(err, ErrConfirmName) {
			t.Fatalf("name %q: %v", wrong, err)
		}
	}
	if f.count(t, `SELECT count(*) FROM people WHERE id::text = $1`, f.anaID) != 1 || f.count(t, `SELECT count(*) FROM usage_events`) != 5 {
		t.Fatal("a refused erase removed something")
	}

	// her name, with stray spaces around it, is enough
	res, err := f.s.ErasePerson(ctx, "", f.anaID, EraseOptions{ConfirmName: "  " + anaName + " "})
	if err != nil {
		t.Fatal(err)
	}
	want := EraseResult{Events: 4, Sessions: 2, Actors: 3, DevicesRevoked: 1, Alerts: 2, Budgets: 1, PullRequests: 1}
	if res.Events != want.Events || res.Sessions != want.Sessions || res.Actors != want.Actors || res.DevicesRevoked != want.DevicesRevoked ||
		res.Alerts != want.Alerts || res.Budgets != want.Budgets || res.PullRequests != want.PullRequests || res.RemovedTotals {
		t.Errorf("result %+v, want %+v", res, want)
	}

	// gone: the person, the detail, the identifiers, the budget and the alerts about them
	for name, q := range map[string]string{
		"person":          `SELECT count(*) FROM people WHERE primary_email = 'a@example.com'`,
		"events":          `SELECT count(*) FROM usage_events WHERE session_id LIKE 'sess-_' AND session_id <> 'sess-9'`,
		"sessions":        `SELECT count(*) FROM sessions WHERE session_id IN ('sess-1', 'sess-2')`,
		"linked actors":   `SELECT count(*) FROM actors WHERE kind IN ('device', 'email', 'github_login') AND (value = '` + f.devA.ID + `' OR value IN ('a@example.com', 'github:ana-gh'))`,
		"budget":          `SELECT count(*) FROM budgets WHERE scope = 'person' AND scope_id = '` + f.anaID + `'`,
		"alerts":          `SELECT count(*) FROM alert_events WHERE ref_id IN ('` + string(event.SourceClaudeCodeLocal) + `:sess-1', '` + f.anaBudget + `')`,
		"pr author":       `SELECT count(*) FROM pull_requests WHERE author_login = 'ana-gh' OR author_email = 'ana-gh@example.com'`,
		"device hostname": `SELECT count(*) FROM devices WHERE id::text = '` + f.devA.ID + `' AND (revoked_at IS NULL OR hostname_hash IS NOT NULL)`,
	} {
		if n := f.count(t, q); n != 0 {
			t.Errorf("%s: %d left", name, n)
		}
	}
	// kept: Bob, and the totals, so the company's history still adds up
	for name, q := range map[string]string{
		"bob":                 `SELECT count(*) FROM people WHERE primary_email = 'b@example.com'`,
		"bob events":          `SELECT count(*) FROM usage_events WHERE session_id = 'sess-9'`,
		"bob alert":           `SELECT count(*) FROM alert_events WHERE ref_id = '` + string(event.SourceClaudeCodeLocal) + `:sess-9'`,
		"bob's PR":            `SELECT count(*) FROM pull_requests WHERE author_login = 'bob-gh'`,
		"one anonymous actor": `SELECT count(*) FROM actors WHERE kind = 'unknown' AND value LIKE 'erased:%' AND person_id IS NULL`,
	} {
		if n := f.count(t, q); n != 1 {
			t.Errorf("%s: %d, want 1", name, n)
		}
	}
	if events, cost := f.totals(t); events != eventsBefore || cost != costBefore {
		t.Errorf("totals changed: %d events, cost %s; before %d, %s", events, cost, eventsBefore, costBefore)
	}
	// Bob's device still works; Ana's is refused
	if _, err := f.s.DeviceByTokenHash(ctx, "token-1"); err != nil {
		t.Errorf("Bob's device: %v", err)
	}
	if _, err := f.s.DeviceByTokenHash(ctx, "token-0"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Ana's device after the erase: %v", err)
	}
	// the anonymous actor is not offered for mapping
	actors, err := f.s.ListActors(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range actors {
		if strings.HasPrefix(a.Value, "erased:") {
			t.Errorf("an erased actor is listed: %+v", a)
		}
	}

	// the audit log keeps counts and ids, never a name or an email
	var details string
	if err := f.s.db.QueryRow(ctx, `SELECT details::text FROM audit_log WHERE action = 'person.erase'`).Scan(&details); err != nil {
		t.Fatalf("audit entry: %v", err)
	}
	for _, leak := range []string{"a@example.com", anaName, "Okafor", "ana-gh"} {
		if strings.Contains(details, leak) {
			t.Errorf("the audit entry contains %q: %s", leak, details)
		}
	}
	if !strings.Contains(details, f.anaID) || !strings.Contains(details, `"events"`) {
		t.Errorf("audit entry %s", details)
	}

	// and it is gone for good
	if _, err := f.s.ErasePerson(ctx, "", f.anaID, EraseOptions{ConfirmName: anaName}); !errors.Is(err, ErrNotFound) {
		t.Errorf("second erase: %v", err)
	}
}

func TestErasePersonRemovingTotals(t *testing.T) {
	f := newEraseFixture(t)
	ctx := context.Background()
	bobEvents := f.count(t, `SELECT coalesce(sum(event_count), 0) FROM usage_daily u JOIN actors a ON a.id = u.actor_id WHERE a.person_id::text = $1`, f.bobID)
	var bobCost string
	if err := f.s.db.QueryRow(ctx, `SELECT coalesce(sum(cost_usd), 0)::numeric(14,6)::text FROM cost_daily_effective WHERE person_id::text = $1`, f.bobID).Scan(&bobCost); err != nil {
		t.Fatal(err)
	}

	res, err := f.s.ErasePerson(ctx, "", f.anaID, EraseOptions{ConfirmName: anaName, RemoveTotals: true})
	if err != nil {
		t.Fatal(err)
	}
	if !res.RemovedTotals || res.DailyRows == 0 || res.Events != 4 {
		t.Errorf("result %+v", res)
	}
	if n := f.count(t, `SELECT count(*) FROM actors WHERE value LIKE 'erased:%'`); n != 0 {
		t.Errorf("%d anonymous actors, want none", n)
	}
	// only Bob's usage is left in the totals
	if events, cost := f.totals(t); events != bobEvents || cost != bobCost {
		t.Errorf("totals %d events, %s; want Bob's %d, %s", events, cost, bobEvents, bobCost)
	}
	if n := f.count(t, `SELECT count(*) FROM plan_usage pu JOIN actors a ON a.id = pu.actor_id WHERE a.person_id IS NULL`); n != 0 {
		t.Errorf("%d plan rows left for no one", n)
	}
}

func TestErasePersonUnknown(t *testing.T) {
	f := newEraseFixture(t)
	if _, err := f.s.ErasePerson(context.Background(), "", id.New(), EraseOptions{ConfirmName: "Ana"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown person: %v", err)
	}
}
