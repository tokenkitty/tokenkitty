package store

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

func TestPeriodAt(t *testing.T) {
	addis, _ := time.LoadLocation("Africa/Addis_Ababa")
	cases := []struct {
		period string
		now    time.Time
		loc    *time.Location
		want   Period
	}{
		{PeriodDay, time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), time.UTC, Period{"2026-12-05", "2026-12-05", "2026-12-05"}},
		// 22:30 UTC is already the next day in Addis Ababa (UTC+3)
		{PeriodDay, time.Date(2026, 12, 5, 22, 30, 0, 0, time.UTC), addis, Period{"2026-12-06", "2026-12-06", "2026-12-06"}},
		{PeriodWeek, time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), time.UTC, Period{"2026-W49", "2026-11-30", "2026-12-06"}},
		// 2026 has 53 ISO weeks; New Year's Day 2027 is in its last one
		{PeriodWeek, time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC), time.UTC, Period{"2026-W53", "2026-12-28", "2027-01-03"}},
		{PeriodWeek, time.Date(2027, 1, 4, 0, 0, 0, 0, time.UTC), time.UTC, Period{"2027-W01", "2027-01-04", "2027-01-10"}},
		{PeriodMonth, time.Date(2026, 2, 14, 0, 0, 0, 0, time.UTC), time.UTC, Period{"2026-02", "2026-02-01", "2026-02-28"}},
		{PeriodMonth, time.Date(2026, 12, 31, 23, 0, 0, 0, time.UTC), addis, Period{"2027-01", "2027-01-01", "2027-01-31"}},
	}
	for _, tc := range cases {
		got, err := PeriodAt(tc.period, tc.now, tc.loc)
		if err != nil || got != tc.want {
			t.Errorf("%s at %s in %s: %+v %v, want %+v", tc.period, tc.now, tc.loc, got, err, tc.want)
		}
	}
	if _, err := PeriodAt("year", time.Now(), time.UTC); err == nil {
		t.Error("unknown period accepted")
	}
	if got := Crossed([]int{100, 50, 80}, 85); !slices.Equal(got, []int{50, 80}) {
		t.Errorf("Crossed = %v", got)
	}
}

func TestBudgets(t *testing.T) {
	s, org := identityStore(t)
	ctx := context.Background()
	str := func(v string) *string { return &v }

	ana, err := s.CreatePerson(ctx, "", PersonInput{DisplayName: str("Ana")})
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.CreateTeam(ctx, "", TeamInput{Name: str("Platform")})
	if err != nil {
		t.Fatal(err)
	}

	orgBudget, err := s.CreateBudget(ctx, "", BudgetInput{Scope: str(ScopeOrg), Period: str(PeriodMonth), AmountUSD: str("1000.00")})
	if err != nil || !slices.Equal(orgBudget.Thresholds, DefaultThresholds) || orgBudget.AmountUSD != "1000.00" || len(orgBudget.Channels) != 0 {
		t.Fatalf("org budget %+v %v", orgBudget, err)
	}
	ch, err := s.CreateChannel(ctx, "", "email", "Leads", []byte("sealed"), "lead@example.com")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateBudget(ctx, "", BudgetInput{Scope: str(ScopeOrg), Period: str(PeriodDay), AmountUSD: str("1"), Channels: []string{id.New()}}); !errors.Is(err, ErrNoChannel) {
		t.Errorf("unknown channel: %v", err)
	}
	anaBudget, err := s.CreateBudget(ctx, "", BudgetInput{Scope: str(ScopePerson), ScopeID: &ana.ID, Period: str(PeriodDay), AmountUSD: str("10"),
		Thresholds: []int{80, 100}, Channels: []string{ch.ID}})
	if err != nil || anaBudget.ScopeLabel != "Ana" || !slices.Equal(anaBudget.Channels, []string{ch.ID}) {
		t.Fatalf("person budget %+v %v", anaBudget, err)
	}
	if _, err := s.CreateBudget(ctx, "", BudgetInput{Scope: str(ScopePerson), ScopeID: str(id.New()), Period: str(PeriodDay), AmountUSD: str("1")}); !errors.Is(err, ErrNoScope) {
		t.Errorf("unknown person: %v", err)
	}

	// move Ana's budget to her team, weekly; the org scope drops any id
	got, err := s.UpdateBudget(ctx, "", anaBudget.ID, BudgetInput{Scope: str(ScopeTeam), ScopeID: &team.ID, Period: str(PeriodWeek)})
	if err != nil || got.ScopeLabel != "Platform" || got.Period != PeriodWeek || got.AmountUSD != "10.00" || !slices.Equal(got.Thresholds, []int{80, 100}) {
		t.Errorf("update %+v %v", got, err)
	}
	if got, err := s.UpdateBudget(ctx, "", anaBudget.ID, BudgetInput{Scope: str(ScopeOrg)}); err != nil || got.ScopeID != "" {
		t.Errorf("to org %+v %v", got, err)
	}
	if _, err := s.UpdateBudget(ctx, "", id.New(), BudgetInput{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update missing: %v", err)
	}
	// deleting a channel takes it off every budget
	if err := s.DeleteChannel(ctx, "", ch.ID); err != nil {
		t.Fatal(err)
	}
	if b, _ := s.GetBudget(ctx, anaBudget.ID); len(b.Channels) != 0 {
		t.Errorf("channels after delete %v", b.Channels)
	}
	if err := s.DeleteBudget(ctx, "", anaBudget.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteBudget(ctx, "", anaBudget.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete twice: %v", err)
	}
	list, _ := s.ListBudgets(ctx)
	if len(list) != 1 || list[0].ID != orgBudget.ID {
		t.Errorf("budgets %+v", list)
	}
	_ = org
}

// TestBudgetStatus: spend is real cost in the current period for the scope;
// subscription usage valued at API prices does not count (D55).
func TestBudgetStatus(t *testing.T) {
	s, org := identityStore(t)
	ctx := context.Background()
	str := func(v string) *string { return &v }
	team, _ := s.CreateTeam(ctx, "", TeamInput{Name: str("Platform")})
	ana, _ := s.CreatePerson(ctx, "", PersonInput{DisplayName: str("Ana"), TeamID: &team.ID})
	bob, _ := s.CreatePerson(ctx, "", PersonInput{DisplayName: str("Bob")})
	actors := map[string]string{"ana": id.New(), "bob": id.New()}
	for name, person := range map[string]string{"ana": ana.ID, "bob": bob.ID} {
		if _, err := s.db.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value, person_id) VALUES ($1, $2, 'device', $3, $4)`, actors[name], org, name, person); err != nil {
			t.Fatal(err)
		}
	}
	day := func(date, actor, repo, billing, cost string) {
		t.Helper()
		if _, err := s.db.Exec(ctx, `INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode, event_count, cost_estimated_usd, estimated_event_count)
			VALUES ($1, $2, 'claude_code_local', 'claude_code', 'local', $3, $4, 'm', $5, 1, $6, 1)`, org, date, actors[actor], repo, billing, cost); err != nil {
			t.Fatal(err)
		}
	}
	day("2026-12-05", "ana", "github.com/acme/api", "api", "6")
	day("2026-12-05", "ana", "github.com/acme/web", "subscription", "100") // API-equivalent: not spend
	day("2026-12-05", "bob", "github.com/acme/api", "api", "3")
	day("2026-12-01", "ana", "github.com/acme/api", "api", "2") // earlier this week and month
	day("2026-11-30", "bob", "github.com/acme/api", "api", "1") // this week, last month

	now := time.Date(2026, 12, 5, 15, 0, 0, 0, time.UTC)
	cases := []struct {
		scope, scopeID, period, amount string
		spent                          string
		pct                            float64
	}{
		{ScopeOrg, "", PeriodDay, "10", "9.000000", 90},
		{ScopeOrg, "", PeriodWeek, "20", "12.000000", 60},
		{ScopeOrg, "", PeriodMonth, "20", "11.000000", 55},
		{ScopePerson, ana.ID, PeriodDay, "5", "6.000000", 120},
		{ScopeTeam, team.ID, PeriodMonth, "16", "8.000000", 50},
		{ScopeRepo, "github.com/acme/web", PeriodDay, "1", "0.000000", 0},
	}
	for _, tc := range cases {
		b := Budget{Scope: tc.scope, ScopeID: tc.scopeID, Period: tc.period, AmountUSD: tc.amount}
		st, err := s.BudgetStatusAt(ctx, b, now)
		if err != nil || st.SpentUSD != tc.spent || st.Percent != tc.pct {
			t.Errorf("%s %s %s: %+v %v, want %s (%v%%)", tc.scope, tc.scopeID, tc.period, st, err, tc.spent, tc.pct)
		}
	}
}
