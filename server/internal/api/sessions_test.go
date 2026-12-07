package api

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

func TestSessionsEndpoint(t *testing.T) {
	start := time.Date(2026, 11, 2, 10, 0, 0, 0, time.UTC)
	r := &fakeReports{org: store.OrgInfo{Name: "Acme", ReportingTZ: "UTC"}, sess: []store.Session{{
		Source: "claude_code_local", SessionID: "s1", Tool: "claude_code", Repo: "github.com/acme/api", PersonKey: personA, Person: "Ana",
		Models: []string{"claude-sonnet-5-5"}, FirstSeen: start, LastSeen: start.Add(90 * time.Minute), Events: 12, Tokens: 4_200_000, CostUSD: "31.400000",
	}}}
	h := reportHandler(r)
	rec := getAs(h, adminToken, "/api/v1/sessions?limit=20&from=2026-11-01&to=2026-11-30&tool=claude_code")
	if rec.Code != 200 {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	var body struct {
		From     string                       `json:"from"`
		Sessions []map[string]json.RawMessage `json:"sessions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.From != "2026-11-01" || len(body.Sessions) != 1 || r.limit != 20 {
		t.Fatalf("body %s, limit %d", rec.Body, r.limit)
	}
	s := body.Sessions[0]
	for k, want := range map[string]string{
		"cost_before_reconciliation_usd": `"31.400000"`, "duration_seconds": "5400", "started_at": `"2026-11-02T10:00:00Z"`,
		"person": `"Ana"`, "tokens": "4200000", "models": `["claude-sonnet-5-5"]`,
	} {
		if string(s[k]) != want {
			t.Errorf("%s = %s, want %s", k, s[k], want)
		}
	}
	// no total anywhere: session costs are for ranking only (D16)
	if strings.Contains(rec.Body.String(), "total") {
		t.Errorf("response has a total: %s", rec.Body)
	}
	if f := r.filters[len(r.filters)-1]; len(f.Tools) != 1 || f.Tools[0] != "claude_code" {
		t.Errorf("filter %+v", f)
	}
	if rec := getAs(h, adminToken, "/api/v1/sessions?limit=0"); rec.Code != 400 {
		t.Errorf("limit 0: %d", rec.Code)
	}
	getAs(h, selfToken, "/api/v1/sessions")
	if f := r.filters[len(r.filters)-1]; len(f.People) != 1 {
		t.Errorf("self sees others: %+v", f)
	}
}
