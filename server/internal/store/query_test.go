package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/internal/id"
	"github.com/tokenkitty/tokenkitty/pricing"
)

// reportStore seeds an org for the report tests and returns its store and the
// ids by name ("ana", "bob", "key-9", "platform").
//
//	ana (team platform), bob (no team), key-9 (an unassigned API key)
//	2026-11-02  ana  claude_code  api repo  sonnet  api billing    3.00 estimated
//	2026-11-02  ana  claude_code  web repo  sonnet  subscription   2.00 estimated (API-equivalent)
//	2026-11-02  bob  codex        api repo  gpt-5.4                1.00 estimated, plus 1 unpriced event
//	2026-11-02  key-9 claude_code (api)     opus                   4.00 reported
//	2026-11-10  ana  claude_code  api repo  sonnet                 5.00 estimated
//	2026-10-20  bob  codex        api repo  gpt-5.4              100.00 (outside the range)
func reportStore(t *testing.T) (*Store, map[string]string) {
	t.Helper()
	db, _ := testDB(t)
	ctx := context.Background()
	org, _, err := EnsureOrg(ctx, db, "Acme", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{"platform": id.New(), "ana": id.New(), "bob": id.New()}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatalf("%s: %v", strings.Fields(sql)[2], err)
		}
	}
	exec(`INSERT INTO teams (id, org_id, name) VALUES ($1, $2, 'platform')`, ids["platform"], org.ID)
	exec(`INSERT INTO people (id, org_id, display_name, team_id) VALUES ($1, $2, 'Ana', $3)`, ids["ana"], org.ID, ids["platform"])
	exec(`INSERT INTO people (id, org_id, display_name) VALUES ($1, $2, 'Bob')`, ids["bob"], org.ID)
	actors := map[string]string{}
	for _, a := range []struct{ name, person string }{{"ana-laptop", "ana"}, {"bob-laptop", "bob"}, {"key-9", ""}} {
		actors[a.name] = id.New()
		var person *string
		if a.person != "" {
			p := ids[a.person]
			person = &p
		}
		exec(`INSERT INTO actors (id, org_id, kind, value, person_id) VALUES ($1, $2, 'api_key', $3, $4)`, actors[a.name], org.ID, a.name, person)
	}
	ids["key-9"] = actors["key-9"]

	day := func(date, actor, tool, origin, repo, model, billing, reported, estimated string, unpriced int) {
		t.Helper()
		estN := 0
		if estimated != "0" {
			estN = 1
		}
		exec(`INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, reasoning_tokens, event_count,
			cost_reported_usd, cost_estimated_usd, estimated_event_count, unpriced_event_count)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, 100, 10, 1000, 5, 2, 1, $10, $11, $12, $13)`,
			org.ID, date, tool+"_"+origin, tool, origin, actors[actor], repo, model, billing, reported, estimated, estN, unpriced)
	}
	day("2026-11-02", "ana-laptop", "claude_code", "local", "github.com/acme/api", "claude-sonnet-4-6", "api", "0", "3.00", 0)
	day("2026-11-02", "ana-laptop", "claude_code", "local", "github.com/acme/web", "claude-sonnet-4-6", "subscription", "0", "2.00", 0)
	day("2026-11-02", "bob-laptop", "codex", "local", "github.com/acme/api", "gpt-5.4", "api", "0", "1.00", 1)
	day("2026-11-02", "key-9", "claude_code", "api", "", "claude-opus-4-6", "api", "4.00", "0", 0)
	day("2026-11-10", "ana-laptop", "claude_code", "local", "github.com/acme/api", "claude-sonnet-4-6", "api", "0", "5.00", 0)
	day("2026-10-20", "bob-laptop", "codex", "local", "github.com/acme/api", "gpt-5.4", "api", "0", "100.00", 0)

	session := func(sid, actor, tool, repo, model, first, last string) {
		t.Helper()
		exec(`INSERT INTO sessions (org_id, source, session_id, tool, actor_id, repo, first_seen_at, last_seen_at, models)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, ARRAY[$9])`, org.ID, tool+"_local", sid, tool, actors[actor], repo, first, last, model)
	}
	session("s-ana", "ana-laptop", "claude_code", "github.com/acme/api", "claude-sonnet-4-6", "2026-11-02T10:00:00Z", "2026-11-02T11:00:00Z")
	session("s-bob", "bob-laptop", "codex", "github.com/acme/api", "gpt-5.4", "2026-10-31T23:00:00Z", "2026-11-01T01:00:00Z") // overlaps the range
	session("s-old", "bob-laptop", "codex", "github.com/acme/api", "gpt-5.4", "2026-10-20T10:00:00Z", "2026-10-20T11:00:00Z")

	return New(db, org.ID, pricing.Default()), ids
}

var november = Filter{From: "2026-11-01", To: "2026-11-30"}

func TestSummary(t *testing.T) {
	s, ids := reportStore(t)
	ctx := context.Background()
	share := func(v float64) *float64 { return &v }

	cases := []struct {
		name   string
		filter func(Filter) Filter
		real   string
		equiv  string
		share  *float64
		people int64
		sess   int64
		unpr   int64
	}{
		{"everything", func(f Filter) Filter { return f }, "13.000000", "2.000000", share(0.6923), 3, 2, 1},
		{"one tool", func(f Filter) Filter { f.Tools = []string{"codex"}; return f }, "1.000000", "0.000000", share(1), 1, 1, 1},
		{"one person", func(f Filter) Filter { f.People = []string{ids["ana"]}; return f }, "8.000000", "2.000000", share(1), 1, 1, 0},
		{"unassigned actor", func(f Filter) Filter { f.People = []string{"actor:" + ids["key-9"]}; return f }, "4.000000", "0.000000", share(0), 1, 0, 0},
		{"one team", func(f Filter) Filter { f.Teams = []string{ids["platform"]}; return f }, "8.000000", "2.000000", share(1), 1, 1, 0},
		{"subscription only", func(f Filter) Filter { f.BillingModes = []string{"subscription"}; return f }, "0.000000", "2.000000", nil, 1, 2, 0},
		{"one repo", func(f Filter) Filter { f.Repos = []string{"github.com/acme/web"}; return f }, "0.000000", "2.000000", nil, 1, 0, 0},
		{"one model", func(f Filter) Filter { f.Models = []string{"gpt-5.4"}; return f }, "1.000000", "0.000000", share(1), 1, 1, 1},
		{"one day", func(f Filter) Filter { f.From, f.To = "2026-11-10", "2026-11-10"; return f }, "5.000000", "0.000000", share(1), 1, 0, 0},
		{"no data", func(f Filter) Filter { f.From, f.To = "2025-01-01", "2025-01-31"; return f }, "0.000000", "0.000000", nil, 0, 0, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.Summary(ctx, tc.filter(november))
			if err != nil {
				t.Fatal(err)
			}
			if got.CostRealUSD != tc.real || got.CostAPIEquivalentUSD != tc.equiv || got.ActivePeople != tc.people ||
				got.Sessions != tc.sess || got.UnpricedEvents != tc.unpr || fmt.Sprint(deref(got.EstimatedShare)) != fmt.Sprint(deref(tc.share)) {
				t.Errorf("got real=%s equiv=%s share=%v people=%d sessions=%d unpriced=%d",
					got.CostRealUSD, got.CostAPIEquivalentUSD, deref(got.EstimatedShare), got.ActivePeople, got.Sessions, got.UnpricedEvents)
			}
		})
	}

	all, _ := s.Summary(ctx, november)
	// 5 rows in range, each with 100/10/1000/5/2 tokens
	if all.Tokens != (Tokens{Input: 500, Output: 50, CacheRead: 5000, CacheWrite: 25, Reasoning: 10}) {
		t.Errorf("tokens %+v", all.Tokens)
	}
}

func deref(f *float64) any {
	if f == nil {
		return nil
	}
	return *f
}

func TestBreakdown(t *testing.T) {
	s, ids := reportStore(t)
	ctx := context.Background()

	cases := []struct {
		dim   string
		limit int
		want  []string // key|label|real|equiv|sessions
	}{
		{DimPerson, 50, []string{
			ids["ana"] + "|Ana|8.000000|2.000000|1",
			"actor:" + ids["key-9"] + "|Unassigned api_key key-9|4.000000|0.000000|0",
			ids["bob"] + "|Bob|1.000000|0.000000|1",
		}},
		{DimTeam, 50, []string{
			ids["platform"] + "|platform|8.000000|2.000000|1",
			"||5.000000|0.000000|1",
		}},
		{DimRepo, 50, []string{
			"github.com/acme/api|github.com/acme/api|9.000000|0.000000|2",
			"||4.000000|0.000000|0",
			"github.com/acme/web|github.com/acme/web|0.000000|2.000000|0",
		}},
		{DimModel, 50, []string{
			"claude-sonnet-4-6|claude-sonnet-4-6|8.000000|2.000000|1",
			"claude-opus-4-6|claude-opus-4-6|4.000000|0.000000|0",
			"gpt-5.4|gpt-5.4|1.000000|0.000000|1",
		}},
		{DimTool, 50, []string{
			"claude_code|claude_code|12.000000|2.000000|1",
			"codex|codex|1.000000|0.000000|1",
		}},
		{DimPerson, 1, []string{ids["ana"] + "|Ana|8.000000|2.000000|1"}},
	}
	for _, tc := range cases {
		t.Run(fmt.Sprintf("%s limit %d", tc.dim, tc.limit), func(t *testing.T) {
			rows, err := s.Breakdown(ctx, november, tc.dim, tc.limit)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range rows {
				got = append(got, fmt.Sprintf("%s|%s|%s|%s|%d", r.Key, r.Label, r.CostRealUSD, r.CostAPIEquivalentUSD, r.Sessions))
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}

	if _, err := s.Breakdown(ctx, november, "source", 10); !errors.Is(err, ErrBadQuery) {
		t.Errorf("unknown dimension: %v", err)
	}
}

func TestTimeseries(t *testing.T) {
	s, _ := reportStore(t)
	ctx := context.Background()

	cases := []struct {
		dim, interval string
		want          []string // period|key|real|equiv
	}{
		{"", IntervalDay, []string{"2026-11-02||8.000000|2.000000", "2026-11-10||5.000000|0.000000"}},
		{DimTool, IntervalWeek, []string{
			"2026-11-02|claude_code|7.000000|2.000000",
			"2026-11-02|codex|1.000000|0.000000",
			"2026-11-09|claude_code|5.000000|0.000000",
		}},
	}
	for _, tc := range cases {
		t.Run(tc.dim+" by "+tc.interval, func(t *testing.T) {
			rows, err := s.Timeseries(ctx, november, tc.dim, tc.interval)
			if err != nil {
				t.Fatal(err)
			}
			var got []string
			for _, r := range rows {
				got = append(got, fmt.Sprintf("%s|%s|%s|%s", r.Period, r.Key, r.CostRealUSD, r.CostAPIEquivalentUSD))
			}
			if strings.Join(got, "\n") != strings.Join(tc.want, "\n") {
				t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(tc.want, "\n"))
			}
		})
	}
	if _, err := s.Timeseries(ctx, november, "", "month"); !errors.Is(err, ErrBadQuery) {
		t.Errorf("unknown interval: %v", err)
	}
	if _, err := s.Timeseries(ctx, november, "source", IntervalDay); !errors.Is(err, ErrBadQuery) {
		t.Errorf("unknown dimension: %v", err)
	}
}

// TestBreakdownBasis: each row says how much of its real cost is our estimate
// and how much is plan fees; the rest was billed by the vendor.
func TestBreakdownBasis(t *testing.T) {
	s, _ := reportStore(t)
	rows, err := s.Breakdown(context.Background(), november, DimTool, 10)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range rows {
		got[r.Key] = r.CostRealUSD + "|" + r.CostEstimatedUSD + "|" + r.CostPlanFeesUSD
	}
	// claude_code: 8.00 estimated locally (subscription usage is API-equivalent, not real) + 4.00 billed through the API
	if got["claude_code"] != "12.000000|8.000000|0.000000" || got["codex"] != "1.000000|1.000000|0.000000" {
		t.Errorf("basis %v", got)
	}
}

func TestTopSessions(t *testing.T) {
	s, ids := reportStore(t)
	ctx := context.Background()
	if _, err := s.db.Exec(ctx, `UPDATE sessions SET cost_usd = CASE session_id WHEN 's-ana' THEN 5.5 WHEN 's-bob' THEN 9 ELSE 50 END,
		total_tokens = 1000, event_count = 3`); err != nil {
		t.Fatal(err)
	}
	got, err := s.TopSessions(ctx, november, 10)
	if err != nil {
		t.Fatal(err)
	}
	// s-old is outside November; s-bob overlaps its first hour
	if len(got) != 2 || got[0].SessionID != "s-bob" || got[1].SessionID != "s-ana" {
		t.Fatalf("sessions %+v", got)
	}
	a := got[1]
	if a.Person != "Ana" || a.PersonKey != ids["ana"] || a.Tool != "claude_code" || a.Repo != "github.com/acme/api" ||
		a.CostUSD != "5.500000" || a.Tokens != 1000 || a.Events != 3 || len(a.Models) != 1 || a.LastSeen.Sub(a.FirstSeen) != time.Hour {
		t.Errorf("ana %+v", a)
	}
	// filters: a person, a tool
	if mine, _ := s.TopSessions(ctx, Filter{From: november.From, To: november.To, People: []string{ids["ana"]}}, 10); len(mine) != 1 || mine[0].SessionID != "s-ana" {
		t.Errorf("person %+v", mine)
	}
	if codex, _ := s.TopSessions(ctx, Filter{From: november.From, To: november.To, Tools: []string{"codex"}}, 1); len(codex) != 1 || codex[0].SessionID != "s-bob" {
		t.Errorf("tool %+v", codex)
	}
	if _, err := s.TopSessions(ctx, november, 0); !errors.Is(err, ErrBadQuery) {
		t.Errorf("limit 0: %v", err)
	}
}
