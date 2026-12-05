package api

import (
	"context"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// BudgetStore is what the budget endpoints need (M4.1).
type BudgetStore interface {
	ListBudgets(ctx context.Context) ([]store.Budget, error)
	GetBudget(ctx context.Context, budgetID string) (store.Budget, error)
	CreateBudget(ctx context.Context, by string, in store.BudgetInput) (store.Budget, error)
	UpdateBudget(ctx context.Context, by, budgetID string, in store.BudgetInput) (store.Budget, error)
	DeleteBudget(ctx context.Context, by, budgetID string) error
	BudgetStatusAt(ctx context.Context, b store.Budget, now time.Time) (store.BudgetStatus, error)
}

const (
	maxThresholds = 10
	maxChannels   = 20
)

type budgetRequest struct {
	Scope      optString   `json:"scope"`
	ScopeID    optString   `json:"scope_id"`
	Period     optString   `json:"period"`
	AmountUSD  json.Number `json:"amount_usd"`
	Thresholds *[]int      `json:"thresholds"`
	Channels   *[]string   `json:"channels"`
}

type budgetStatusJSON struct {
	PeriodKey string  `json:"period_key"`
	From      string  `json:"from"`
	To        string  `json:"to"`
	SpentUSD  string  `json:"spent_usd"`
	Percent   float64 `json:"percent"`
}

type budgetJSON struct {
	ID         string            `json:"id"`
	Scope      string            `json:"scope"`
	ScopeID    *string           `json:"scope_id"`
	ScopeLabel *string           `json:"scope_label"`
	Period     string            `json:"period"`
	AmountUSD  string            `json:"amount_usd"`
	Thresholds []int             `json:"thresholds"`
	Channels   []string          `json:"channels"`
	Status     *budgetStatusJSON `json:"status"`
}

func toBudgetJSON(b store.Budget, st *store.BudgetStatus) budgetJSON {
	out := budgetJSON{ID: b.ID, Scope: b.Scope, ScopeID: orNil(b.ScopeID), ScopeLabel: orNil(b.ScopeLabel), Period: b.Period,
		AmountUSD: b.AmountUSD, Thresholds: b.Thresholds, Channels: b.Channels}
	if st != nil {
		out.Status = &budgetStatusJSON{PeriodKey: st.Period.Key, From: st.Period.From, To: st.Period.To, SpentUSD: st.SpentUSD, Percent: st.Percent}
	}
	return out
}

// budgetInput validates a create (create true) or change request.
func budgetInput(req budgetRequest, create bool) (in store.BudgetInput, field, problem string) {
	in.Scope, in.ScopeID, in.Period = req.Scope.ptr(), req.ScopeID.ptr(), req.Period.ptr()
	if create && (in.Scope == nil || *in.Scope == "") {
		return in, "scope", "is required"
	}
	if in.Scope != nil && !slices.Contains([]string{store.ScopeOrg, store.ScopeTeam, store.ScopePerson, store.ScopeRepo}, *in.Scope) {
		return in, "scope", "must be org, team, person or repo"
	}
	if in.Scope != nil {
		id := ""
		if in.ScopeID != nil {
			id = *in.ScopeID
		}
		switch *in.Scope {
		case store.ScopeOrg:
			if id != "" {
				return in, "scope_id", "must be empty for the org"
			}
		case store.ScopeTeam, store.ScopePerson:
			if !uuidRe.MatchString(id) {
				return in, "scope_id", "must be a " + *in.Scope + " id"
			}
		case store.ScopeRepo:
			if id == "" || event.CheckRepo(id) != nil {
				return in, "scope_id", "must be a repo such as github.com/acme/api"
			}
		}
	} else if in.ScopeID != nil {
		return in, "scope", "is required when scope_id changes"
	}
	if create && (in.Period == nil || *in.Period == "") {
		return in, "period", "is required"
	}
	if in.Period != nil && !slices.Contains([]string{store.PeriodDay, store.PeriodWeek, store.PeriodMonth}, *in.Period) {
		return in, "period", "must be day, week or month"
	}
	if req.AmountUSD != "" {
		amount, ok := money2(string(req.AmountUSD))
		if !ok {
			return in, "amount_usd", "must be more than 0, with at most 2 decimals"
		}
		in.AmountUSD = &amount
	} else if create {
		return in, "amount_usd", "is required"
	}
	if req.Thresholds != nil {
		t := slices.Clone(*req.Thresholds)
		slices.Sort(t)
		if len(t) == 0 || len(t) > maxThresholds || t[0] < 1 || t[len(t)-1] > 1000 || len(slices.Compact(slices.Clone(t))) != len(t) {
			return in, "thresholds", "must be 1 to 10 different percentages from 1 to 1000"
		}
		in.Thresholds = t
	}
	if req.Channels != nil {
		c := *req.Channels
		if len(c) > maxChannels {
			return in, "channels", "at most 20"
		}
		for _, id := range c {
			if !uuidRe.MatchString(id) {
				return in, "channels", "must be channel ids"
			}
		}
		in.Channels = append([]string{}, c...)
	}
	return in, "", ""
}

// money2 checks a positive amount with at most 2 decimals and returns it as "123.40".
func money2(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if _, frac, ok := strings.Cut(s, "."); ok && len(frac) > 2 {
		return "", false
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok || r.Sign() <= 0 || r.Cmp(big.NewRat(1_000_000_000_000, 1)) >= 0 {
		return "", false
	}
	return r.FloatString(2), true
}

func budgetFailed(o Options, w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such budget")
	case errors.Is(err, store.ErrNoScope):
		writeFieldError(w, "scope_id", "no such team or person")
	case errors.Is(err, store.ErrNoChannel):
		writeFieldError(w, "channels", "no such notification channel")
	default:
		o.Logger.Error("budget request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "the budget request failed")
	}
}

func mountBudgets(mux *http.ServeMux, o Options) {
	admin := func(h http.HandlerFunc) http.HandlerFunc { return requireUser(o, h, store.RoleAdmin) }
	reader := func(h http.HandlerFunc) http.HandlerFunc { return requireUser(o, h, store.RoleAdmin, store.RoleViewer) }
	by := func(r *http.Request) string { return userFrom(r.Context()).ID }
	withStatus := func(ctx context.Context, b store.Budget) budgetJSON {
		st, err := o.Budgets.BudgetStatusAt(ctx, b, time.Now())
		if err != nil {
			o.Logger.Error("budget status failed", "budget_id", b.ID, "err", err)
			return toBudgetJSON(b, nil)
		}
		return toBudgetJSON(b, &st)
	}

	mux.HandleFunc("GET /api/v1/budgets", reader(func(w http.ResponseWriter, r *http.Request) {
		list, err := o.Budgets.ListBudgets(r.Context())
		if err != nil {
			budgetFailed(o, w, err)
			return
		}
		out := make([]budgetJSON, 0, len(list))
		for _, b := range list {
			out = append(out, withStatus(r.Context(), b))
		}
		writeJSON(w, http.StatusOK, map[string]any{"budgets": out})
	}))
	mux.HandleFunc("POST /api/v1/budgets", admin(func(w http.ResponseWriter, r *http.Request) {
		var req budgetRequest
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		in, field, problem := budgetInput(req, true)
		if field != "" {
			writeFieldError(w, field, problem)
			return
		}
		b, err := o.Budgets.CreateBudget(r.Context(), by(r), in)
		if err != nil {
			budgetFailed(o, w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"budget": withStatus(r.Context(), b)})
	}))
	mux.HandleFunc("PATCH /api/v1/budgets/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		budgetID, ok := pathID(w, r)
		if !ok {
			return
		}
		var req budgetRequest
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		in, field, problem := budgetInput(req, false)
		if field != "" {
			writeFieldError(w, field, problem)
			return
		}
		b, err := o.Budgets.UpdateBudget(r.Context(), by(r), budgetID, in)
		if err != nil {
			budgetFailed(o, w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"budget": withStatus(r.Context(), b)})
	}))
	mux.HandleFunc("DELETE /api/v1/budgets/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		budgetID, ok := pathID(w, r)
		if !ok {
			return
		}
		if err := o.Budgets.DeleteBudget(r.Context(), by(r), budgetID); err != nil {
			budgetFailed(o, w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}
