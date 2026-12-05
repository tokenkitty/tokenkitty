package api

import (
	"context"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

type fakeBudgets struct {
	in  store.BudgetInput
	err error
}

func (f *fakeBudgets) ListBudgets(context.Context) ([]store.Budget, error) {
	return []store.Budget{{ID: personX, Scope: "team", ScopeID: teamX, ScopeLabel: "Platform", Period: "month", AmountUSD: "500.00",
		Thresholds: []int{50, 80, 100}, Channels: []string{}}}, f.err
}
func (f *fakeBudgets) GetBudget(context.Context, string) (store.Budget, error) {
	return store.Budget{}, f.err
}
func (f *fakeBudgets) CreateBudget(_ context.Context, _ string, in store.BudgetInput) (store.Budget, error) {
	f.in = in
	return store.Budget{ID: personX, Scope: *in.Scope, Period: *in.Period, AmountUSD: *in.AmountUSD, Thresholds: []int{50}, Channels: []string{}}, f.err
}
func (f *fakeBudgets) UpdateBudget(_ context.Context, _, _ string, in store.BudgetInput) (store.Budget, error) {
	f.in = in
	return store.Budget{ID: personX, Scope: "org", Period: "day", AmountUSD: "1.00", Channels: []string{}}, f.err
}
func (f *fakeBudgets) DeleteBudget(context.Context, string, string) error { return f.err }
func (f *fakeBudgets) BudgetStatusAt(_ context.Context, b store.Budget, _ time.Time) (store.BudgetStatus, error) {
	return store.BudgetStatus{Period: store.Period{Key: "2026-12", From: "2026-12-01", To: "2026-12-31"}, SpentUSD: "412.500000", Percent: 82.5}, nil
}

func budgetHandler(f *fakeBudgets) http.Handler {
	u := newFakeUsers()
	u.sessions[auth.Hash(adminToken)] = "admin@example.com"
	u.sessions[auth.Hash("tk_ses_viewer")] = "oidc@example.com"
	u.sessions[auth.Hash(selfToken)] = "dev@example.com"
	return NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil }, Users: u, Budgets: f})
}

func TestBudgetAccess(t *testing.T) {
	h := budgetHandler(&fakeBudgets{})
	rec := send(h, "tk_ses_viewer", "GET", "/api/v1/budgets", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"percent":82.5`) || !strings.Contains(rec.Body.String(), `"scope_label":"Platform"`) {
		t.Errorf("viewer list: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, selfToken, "GET", "/api/v1/budgets", ""); rec.Code != 403 {
		t.Errorf("self list: %d", rec.Code)
	}
	if rec := send(h, "tk_ses_viewer", "POST", "/api/v1/budgets", `{"scope":"org","period":"day","amount_usd":"5"}`); rec.Code != 403 {
		t.Errorf("viewer create: %d", rec.Code)
	}
}

func TestBudgetValidation(t *testing.T) {
	cases := []struct {
		name, method, body string
		status             int
		field              string
	}{
		{"org budget, number amount", "POST", `{"scope":"org","period":"month","amount_usd":1000}`, 201, ""},
		{"team budget, string amount", "POST", `{"scope":"team","scope_id":"` + teamX + `","period":"week","amount_usd":"250.5","thresholds":[100,50]}`, 201, ""},
		{"repo budget", "POST", `{"scope":"repo","scope_id":"github.com/acme/api","period":"day","amount_usd":"20"}`, 201, ""},
		{"no scope", "POST", `{"period":"day","amount_usd":"5"}`, 400, "scope"},
		{"bad scope", "POST", `{"scope":"company","period":"day","amount_usd":"5"}`, 400, "scope"},
		{"org with an id", "POST", `{"scope":"org","scope_id":"` + teamX + `","period":"day","amount_usd":"5"}`, 400, "scope_id"},
		{"team without an id", "POST", `{"scope":"team","period":"day","amount_usd":"5"}`, 400, "scope_id"},
		{"repo that is a path", "POST", `{"scope":"repo","scope_id":"/home/dev/api","period":"day","amount_usd":"5"}`, 400, "scope_id"},
		{"no period", "POST", `{"scope":"org","amount_usd":"5"}`, 400, "period"},
		{"yearly", "POST", `{"scope":"org","period":"year","amount_usd":"5"}`, 400, "period"},
		{"no amount", "POST", `{"scope":"org","period":"day"}`, 400, "amount_usd"},
		{"zero amount", "POST", `{"scope":"org","period":"day","amount_usd":0}`, 400, "amount_usd"},
		{"three decimals", "POST", `{"scope":"org","period":"day","amount_usd":"5.125"}`, 400, "amount_usd"},
		{"duplicate thresholds", "POST", `{"scope":"org","period":"day","amount_usd":"5","thresholds":[80,80]}`, 400, "thresholds"},
		{"threshold zero", "POST", `{"scope":"org","period":"day","amount_usd":"5","thresholds":[0,50]}`, 400, "thresholds"},
		{"bad channel", "POST", `{"scope":"org","period":"day","amount_usd":"5","channels":["slack"]}`, 400, "channels"},
		{"change only the amount", "PATCH", `{"amount_usd":"75"}`, 200, ""},
		{"id without scope", "PATCH", `{"scope_id":"` + teamX + `"}`, 400, "scope"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeBudgets{}
			path := "/api/v1/budgets"
			if tc.method == "PATCH" {
				path += "/" + personX
			}
			rec := send(budgetHandler(f), adminToken, tc.method, path, tc.body)
			if rec.Code != tc.status || (tc.field != "" && !strings.Contains(rec.Body.String(), `"field":"`+tc.field+`"`)) {
				t.Errorf("%d %s, want %d on %q", rec.Code, rec.Body, tc.status, tc.field)
			}
		})
	}

	f := &fakeBudgets{}
	send(budgetHandler(f), adminToken, "POST", "/api/v1/budgets", `{"scope":"team","scope_id":"`+teamX+`","period":"week","amount_usd":"250.5","thresholds":[100,50]}`)
	if *f.in.AmountUSD != "250.50" || f.in.Thresholds[0] != 50 || f.in.Thresholds[1] != 100 {
		t.Errorf("normalized input %+v", f.in)
	}
	g := &fakeBudgets{}
	send(budgetHandler(g), adminToken, "PATCH", "/api/v1/budgets/"+personX, `{"amount_usd":"75"}`)
	if g.in.Scope != nil || g.in.Period != nil || g.in.Thresholds != nil || *g.in.AmountUSD != "75.00" {
		t.Errorf("partial change %+v", g.in)
	}
}

func TestBudgetErrors(t *testing.T) {
	for err, want := range map[error]int{store.ErrNotFound: 404, store.ErrNoScope: 400} {
		rec := send(budgetHandler(&fakeBudgets{err: err}), adminToken, "PATCH", "/api/v1/budgets/"+personX, `{"amount_usd":"5"}`)
		if rec.Code != want {
			t.Errorf("%v: %d", err, rec.Code)
		}
	}
	if rec := send(budgetHandler(&fakeBudgets{}), adminToken, "DELETE", "/api/v1/budgets/"+personX, ""); rec.Code != 204 {
		t.Errorf("delete: %d", rec.Code)
	}
}
