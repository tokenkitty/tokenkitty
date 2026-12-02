package store

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/tokenkitty/tokenkitty/internal/id"
	"github.com/tokenkitty/tokenkitty/pricing"
)

// TestPlanFees checks that plan fees are real cost (D44): one fee per person,
// tool, plan and month with usage, spread over the month's days, while the
// per-token value of plan usage is API-equivalent.
func TestPlanFees(t *testing.T) {
	db, _ := testDB(t)
	ctx := context.Background()
	org, _, err := EnsureOrg(ctx, db, "Acme", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	s := New(db, org.ID, pricing.Default())
	if err := s.SyncPlanPrices(ctx); err != nil { // claude_pro $20, claude_team_premium $125, chatgpt_free $0
		t.Fatal(err)
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	ana, bob := id.New(), id.New()
	exec(`INSERT INTO people (id, org_id, display_name) VALUES ($1, $3, 'Ana'), ($2, $3, 'Bob')`, ana, bob, org.ID)
	actors := map[string]string{}
	for name, person := range map[string]*string{"ana-laptop": &ana, "ana-desktop": &ana, "bob-laptop": &bob, "stray": nil} {
		actors[name] = id.New()
		exec(`INSERT INTO actors (id, org_id, kind, value, person_id) VALUES ($1, $2, 'device', $3, $4)`, actors[name], org.ID, name, person)
	}
	plan := func(month, actor, tool, plan, billing string) {
		t.Helper()
		exec(`INSERT INTO plan_usage (org_id, month, actor_id, tool, plan, billing_mode, event_count) VALUES ($1, $2, $3, $4, $5, $6, 3)`,
			org.ID, month, actors[actor], tool, plan, billing)
	}
	plan("2026-11-01", "ana-laptop", "claude_code", "claude_pro", "subscription")
	plan("2026-11-01", "ana-desktop", "claude_code", "claude_pro", "subscription") // same person: still one fee
	plan("2026-11-01", "ana-laptop", "codex", "chatgpt_free", "subscription")      // free: no fee
	plan("2026-11-01", "bob-laptop", "claude_code", "claude_team_premium", "seat")
	plan("2026-11-01", "stray", "codex", "chatgpt_pro", "subscription") // no price: no fee
	plan("2026-12-01", "ana-laptop", "claude_code", "claude_pro", "subscription")
	plan("2026-10-01", "stray", "claude_code", "claude_pro", "subscription") // an unassigned actor pays its own fee

	// token usage on the plans: API-equivalent value, not real cost
	exec(`INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode, input_tokens, event_count,
		cost_estimated_usd, estimated_event_count) VALUES
		($1, '2026-11-05', 'claude_code_local', 'claude_code', 'local', $2, 'github.com/acme/api', 'claude-sonnet-5', 'subscription', 100, 3, 50, 3),
		($1, '2026-11-05', 'claude_code_local', 'claude_code', 'local', $3, 'github.com/acme/api', 'claude-sonnet-5', 'seat', 100, 3, 70, 3)`,
		org.ID, actors["ana-laptop"], actors["bob-laptop"])

	type totals struct{ fees, real, equiv string }
	sum := func(from, to string) (map[string]totals, string) {
		t.Helper()
		rows, err := db.Query(ctx, `
			SELECT person_key,
				round(coalesce(sum(cost_usd) FILTER (WHERE cost_basis = 'plan_fee'), 0), 6)::text,
				round(coalesce(sum(cost_usd) FILTER (WHERE NOT is_api_equivalent), 0), 6)::text,
				round(coalesce(sum(cost_usd) FILTER (WHERE is_api_equivalent), 0), 6)::text
			FROM cost_daily_effective_between($1, $2, $3) GROUP BY 1`, org.ID, from, to)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := map[string]totals{}
		for rows.Next() {
			var key string
			var v totals
			if err := rows.Scan(&key, &v.fees, &v.real, &v.equiv); err != nil {
				t.Fatal(err)
			}
			name := map[string]string{ana: "ana", bob: "bob", "actor:" + actors["stray"]: "stray"}[key]
			out[name] = v
		}
		var models []string
		mrows, _ := db.Query(ctx, `SELECT DISTINCT model || '/' || billing_mode || '/' || is_api_equivalent FROM cost_daily_effective_between($1, $2, $3)
			WHERE cost_basis = 'plan_fee' ORDER BY 1`, org.ID, from, to)
		for mrows.Next() {
			var m string
			_ = mrows.Scan(&m)
			models = append(models, m)
		}
		mrows.Close()
		return out, strings.Join(models, ",")
	}

	cases := []struct {
		from, to string
		want     map[string]totals
		models   string
	}{
		{"2026-11-01", "2026-11-30", map[string]totals{
			"ana": {"20.000000", "20.000000", "50.000000"},   // one $20 fee for two devices; $50 of tokens is API-equivalent
			"bob": {"125.000000", "125.000000", "70.000000"}, // a seat plan works the same way
		}, "plan:claude_pro/subscription/false,plan:claude_team_premium/seat/false"},
		{"2026-11-16", "2026-11-30", map[string]totals{ // half of November
			"ana": {"10.000000", "10.000000", "0.000000"},
			"bob": {"62.500000", "62.500000", "0.000000"},
		}, "plan:claude_pro/subscription/false,plan:claude_team_premium/seat/false"},
		{"2026-11-30", "2026-12-01", map[string]totals{ // one day of each month: 20/30 + 20/31
			"ana": {"1.311828", "1.311828", "0.000000"},
			"bob": {"4.166667", "4.166667", "0.000000"},
		}, "plan:claude_pro/subscription/false,plan:claude_team_premium/seat/false"},
		{"2026-10-01", "2026-10-31", map[string]totals{
			"stray": {"20.000000", "20.000000", "0.000000"},
		}, "plan:claude_pro/subscription/false"},
		{"2027-01-01", "2027-01-31", map[string]totals{}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.from+".."+tc.to, func(t *testing.T) {
			got, models := sum(tc.from, tc.to)
			if fmt.Sprint(got) != fmt.Sprint(tc.want) {
				t.Errorf("totals\n%v\nwant\n%v", got, tc.want)
			}
			if models != tc.models {
				t.Errorf("fee rows %q, want %q", models, tc.models)
			}
		})
	}

	// the reports' summary counts fees as real cost
	tot, err := s.Summary(ctx, Filter{From: "2026-11-01", To: "2026-11-30"})
	if err != nil {
		t.Fatal(err)
	}
	if tot.CostRealUSD != "145.000000" || tot.CostAPIEquivalentUSD != "120.000000" {
		t.Errorf("summary real %s equivalent %s, want 145 and 120", tot.CostRealUSD, tot.CostAPIEquivalentUSD)
	}
}

func TestSummaryPlanFees(t *testing.T) {
	db, _ := testDB(t)
	ctx := context.Background()
	org, _, err := EnsureOrg(ctx, db, "Acme", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	s := New(db, org.ID, pricing.Default())
	if err := s.SyncPlanPrices(ctx); err != nil {
		t.Fatal(err)
	}
	actor := id.New()
	if _, err := db.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value) VALUES ($1, $2, 'device', 'd')`, actor, org.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(ctx, `INSERT INTO plan_usage (org_id, month, actor_id, tool, plan, billing_mode, event_count) VALUES
		($1, '2026-11-01', $2, 'claude_code', 'claude_pro', 'subscription', 1),
		($1, '2026-11-01', $2, 'codex', 'chatgpt_pro', 'subscription', 1)`, org.ID, actor); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name  string
		f     Filter
		fees  string
		plans string
	}{
		{"all", Filter{From: "2026-11-01", To: "2026-11-30"}, "20.000000", "chatgpt_pro"},
		{"claude only", Filter{From: "2026-11-01", To: "2026-11-30", Tools: []string{"claude_code"}}, "20.000000", ""},
		{"another month", Filter{From: "2026-12-01", To: "2026-12-31"}, "0.000000", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := s.Summary(ctx, tc.f)
			if err != nil {
				t.Fatal(err)
			}
			if got.CostPlanFeesUSD != tc.fees || strings.Join(got.UnpricedPlans, ",") != tc.plans {
				t.Errorf("fees %s unpriced %v, want %s %q", got.CostPlanFeesUSD, got.UnpricedPlans, tc.fees, tc.plans)
			}
		})
	}
}
