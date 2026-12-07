package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

type fakeMyData struct{ asked []string }

func (f *fakeMyData) MyData(_ context.Context, personID string, recent int) (store.MyData, error) {
	f.asked = append(f.asked, personID)
	if personID != "p2" {
		return store.MyData{}, store.ErrNotFound
	}
	at := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	est := "0.012300"
	return store.MyData{
		DisplayName: "Dev", PrimaryEmail: "dev@example.com", Events: 2, FirstEvent: &at, LastEvent: &at,
		Actors: []store.Actor{{Kind: "device", Value: "d1", DeviceOS: "windows", FirstSeenAt: at, LastUsedOn: "2026-12-05"}},
		Recent: []store.StoredEvent{{EventID: "e1", Source: "claude_code_local", Tool: "claude_code", Origin: "local", Granularity: "turn",
			OccurredAt: at, SessionID: "s1", Repo: "github.com/acme/api", Model: "claude-sonnet-5-5", Provider: "anthropic",
			ActorKind: "device", ActorValue: "d1", InputTokens: 100, Requests: 1, CostEstimatedUSD: &est, BillingMode: "api", IngestedAt: at}},
	}, nil
}

// allHandler mounts every store, with an admin, a viewer, a developer linked
// to person p2 and a developer with no person.
func allHandler(md *fakeMyData) http.Handler {
	u := newFakeUsers()
	u.users["lone@example.com"] = store.User{ID: "u4", Email: "lone@example.com", Role: store.RoleSelf}
	u.sessions[auth.Hash(adminToken)] = "admin@example.com"
	u.sessions[auth.Hash("tk_ses_viewer")] = "oidc@example.com"
	u.sessions[auth.Hash(selfToken)] = "dev@example.com"
	u.sessions[auth.Hash(loneToken)] = "lone@example.com"
	return NewHandler(Options{
		Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil }, Users: u,
		Reports: &fakeReports{org: store.OrgInfo{Name: "Acme", ReportingTZ: "UTC"}}, Identity: &fakeIdentity{}, Org: &fakeOrg{},
		Integrations: &fakeIntegrations{}, Budgets: &fakeBudgets{}, Channels: &fakeChannels{}, Alerts: &fakeAlerts{}, MyData: md,
	})
}

func TestMyDataEndpoint(t *testing.T) {
	md := &fakeMyData{}
	h := allHandler(md)
	rec := getAs(h, selfToken, "/api/v1/me/data")
	if rec.Code != 200 || len(md.asked) != 1 || md.asked[0] != "p2" {
		t.Fatalf("self: %d %s %v", rec.Code, rec.Body, md.asked)
	}
	var body struct {
		Linked     bool                         `json:"linked"`
		Identities []map[string]any             `json:"identities"`
		Events     map[string]any               `json:"events"`
		Recent     []map[string]json.RawMessage `json:"recent_events"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Linked || len(body.Identities) != 1 || body.Identities[0]["device_os"] != "windows" || body.Events["count"] != float64(2) || len(body.Recent) != 1 {
		t.Errorf("body %s", rec.Body)
	}
	// every stored column is named, unknown values are null
	e := body.Recent[0]
	for _, k := range []string{"event_id", "source", "tool", "origin", "granularity", "occurred_at", "session_id", "repo", "model", "provider", "actor",
		"input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "cache_write_1h_tokens", "reasoning_tokens", "requests",
		"cost_reported_usd", "cost_estimated_usd", "pricing_version", "billing_mode", "plan", "collector_version", "source_version", "ingested_at"} {
		if _, ok := e[k]; !ok {
			t.Errorf("missing field %s", k)
		}
	}
	if string(e["cost_reported_usd"]) != "null" || string(e["cost_estimated_usd"]) != `"0.012300"` || string(e["actor"]) != `"device d1"` {
		t.Errorf("event %s", rec.Body)
	}

	// no person linked: nothing to show, and nobody else's data
	for _, token := range []string{loneToken, adminToken} {
		rec := getAs(h, token, "/api/v1/me/data")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"linked":false`) {
			t.Errorf("%s: %d %s", token, rec.Code, rec.Body)
		}
	}
	if len(md.asked) != 1 {
		t.Errorf("store asked for %v", md.asked)
	}
	if rec := get(h, "/api/v1/me/data", nil); rec.Code != 401 {
		t.Errorf("anonymous: %d", rec.Code)
	}
}

// TestSelfRoleAccess: a developer can reach only their own reports and data;
// every team-wide or admin endpoint refuses them (M4.4).
func TestSelfRoleAccess(t *testing.T) {
	h := allHandler(&fakeMyData{})
	refused := []string{
		"GET /api/v1/budgets", "POST /api/v1/budgets", "GET /api/v1/alerts", "GET /api/v1/alerts/runaway", "PUT /api/v1/alerts/runaway",
		"GET /api/v1/channels", "POST /api/v1/channels", "GET /api/v1/people", "POST /api/v1/people", "GET /api/v1/teams",
		"GET /api/v1/actors", "GET /api/v1/integrations", "PUT /api/v1/integrations/github", "GET /api/v1/org", "PATCH /api/v1/org",
	}
	for _, route := range refused {
		method, path, _ := strings.Cut(route, " ")
		body := ""
		if method != "GET" {
			body = "{}"
		}
		if rec := send(h, selfToken, method, path, body); rec.Code != http.StatusForbidden {
			t.Errorf("%s as a developer: %d", route, rec.Code)
		}
	}
	allowed := []string{"/api/v1/me", "/api/v1/me/data", "/api/v1/summary", "/api/v1/timeseries", "/api/v1/breakdown?dimension=tool",
		"/api/v1/efficiency", "/api/v1/sessions", "/api/v1/export.csv?dimension=repo"}
	for _, path := range allowed {
		if rec := getAs(h, selfToken, path); rec.Code != http.StatusOK {
			t.Errorf("%s as a developer: %d %s", path, rec.Code, rec.Body)
		}
	}
}
