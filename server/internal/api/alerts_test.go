package api

import (
	"context"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

type fakeAlerts struct {
	limit int
	rule  *store.RunawayRule
	err   error
}

func (f *fakeAlerts) ListAlerts(_ context.Context, limit int) ([]store.Alert, error) {
	f.limit = limit
	sent := time.Date(2026, 12, 5, 12, 1, 0, 0, time.UTC)
	return []store.Alert{
		{ID: personX, Kind: store.AlertBudget, RefID: teamX, PeriodKey: "2026-12", Threshold: 80, Title: "Acme reached 80% of its monthly budget",
			Text: "$85.00 of $100.00", Data: map[string]any{"percent": 85}, Status: store.AlertSent, Attempts: 1,
			CreatedAt: time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC), SentAt: &sent},
		{ID: teamX, Kind: store.AlertBudget, RefID: teamX, PeriodKey: "2026-12", Threshold: 50, Status: store.AlertFailed, LastError: "Ops: the receiver answered 503"},
	}, f.err
}
func (f *fakeAlerts) GetRunawayRule(context.Context) (store.RunawayRule, error) {
	return store.RunawayRule{MaxSessionUSD: "50.00", Channels: []string{}}, f.err
}
func (f *fakeAlerts) SetRunawayRule(_ context.Context, _ string, r store.RunawayRule) (store.RunawayRule, error) {
	f.rule = &r
	return r, f.err
}

func alertHandler(f *fakeAlerts) http.Handler {
	u := newFakeUsers()
	u.sessions[auth.Hash(adminToken)] = "admin@example.com"
	u.sessions[auth.Hash("tk_ses_viewer")] = "oidc@example.com"
	u.sessions[auth.Hash(selfToken)] = "dev@example.com"
	return NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil }, Users: u, Alerts: f})
}

func TestAlertHistory(t *testing.T) {
	f := &fakeAlerts{}
	h := alertHandler(f)
	rec := send(h, "tk_ses_viewer", "GET", "/api/v1/alerts?limit=20", "")
	body := rec.Body.String()
	if rec.Code != 200 || f.limit != 20 || !strings.Contains(body, `"status":"sent"`) || !strings.Contains(body, `"sent_at":"2026-12-05T12:01:00Z"`) ||
		!strings.Contains(body, `"last_error":"Ops: the receiver answered 503"`) || !strings.Contains(body, `"data":{}`) {
		t.Errorf("history: %d %s", rec.Code, body)
	}
	if rec := send(h, selfToken, "GET", "/api/v1/alerts", ""); rec.Code != 403 {
		t.Errorf("self: %d", rec.Code)
	}
	if rec := send(h, adminToken, "GET", "/api/v1/alerts?limit=0", ""); rec.Code != 400 {
		t.Errorf("bad limit: %d", rec.Code)
	}
	if send(h, adminToken, "GET", "/api/v1/alerts", ""); f.limit != 100 {
		t.Errorf("default limit %d", f.limit)
	}
}

func TestRunawayRuleEndpoints(t *testing.T) {
	f := &fakeAlerts{}
	h := alertHandler(f)
	rec := send(h, "tk_ses_viewer", "GET", "/api/v1/alerts/runaway", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"max_session_usd":"50.00"`) || !strings.Contains(rec.Body.String(), `"max_tokens_per_hour":null`) {
		t.Errorf("get: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, "tk_ses_viewer", "PUT", "/api/v1/alerts/runaway", `{}`); rec.Code != 403 {
		t.Errorf("viewer put: %d", rec.Code)
	}
	rec = send(h, adminToken, "PUT", "/api/v1/alerts/runaway", `{"max_session_usd":"75.5","max_tokens_per_hour":2000000,"channels":["`+teamX+`"]}`)
	if rec.Code != 200 || f.rule.MaxSessionUSD != "75.50" || f.rule.MaxTokensPerHour != 2_000_000 || !slices.Equal(f.rule.Channels, []string{teamX}) {
		t.Errorf("put: %d %+v", rec.Code, f.rule)
	}
	// missing or null limits are off
	if rec := send(h, adminToken, "PUT", "/api/v1/alerts/runaway", `{"max_session_usd":null}`); rec.Code != 200 || f.rule.Enabled() || f.rule.Channels == nil {
		t.Errorf("off: %d %+v", rec.Code, f.rule)
	}

	bad := []struct{ body, field string }{
		{`{"max_session_usd":"0"}`, "max_session_usd"},
		{`{"max_session_usd":"1.234"}`, "max_session_usd"},
		{`{"max_tokens_per_hour":0}`, "max_tokens_per_hour"},
		{`{"max_tokens_per_hour":-5}`, "max_tokens_per_hour"},
		{`{"channels":["nope"]}`, "channels"},
	}
	for _, tc := range bad {
		rec := send(h, adminToken, "PUT", "/api/v1/alerts/runaway", tc.body)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), `"field":"`+tc.field+`"`) {
			t.Errorf("%s: %d %s", tc.body, rec.Code, rec.Body)
		}
	}
	if rec := send(h, adminToken, "PUT", "/api/v1/alerts/runaway", `{"extra":1}`); rec.Code != 400 {
		t.Errorf("unknown field: %d", rec.Code)
	}
	g := &fakeAlerts{err: store.ErrNoChannel}
	if rec := send(alertHandler(g), adminToken, "PUT", "/api/v1/alerts/runaway", `{"channels":["`+teamX+`"]}`); rec.Code != 400 ||
		!strings.Contains(rec.Body.String(), `"field":"channels"`) {
		t.Errorf("unknown channel: %d %s", rec.Code, rec.Body)
	}
}
