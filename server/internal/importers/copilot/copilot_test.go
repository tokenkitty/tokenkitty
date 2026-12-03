package copilot

import (
	"context"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/importers"
)

const (
	fixtures  = "../../../../fixtures/copilot"
	testToken = "github_pat_test_secret"
)

type fakeAPI struct {
	mu       sync.Mutex
	requests []string
	status   []int
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.URL.Path+"?"+r.URL.RawQuery)
	var status int
	if len(f.status) > 0 {
		status, f.status = f.status[0], f.status[1:]
	}
	f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+testToken || r.Header.Get("X-GitHub-Api-Version") != "2026-03-10" {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"message":"Bad credentials"}`)
		return
	}
	if status != 0 {
		w.Header().Set("x-ratelimit-remaining", "0")
		w.Header().Set("retry-after", "3")
		w.WriteHeader(status)
		fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
		return
	}
	q := r.URL.Query()
	var file string
	switch {
	case r.URL.Path == "/orgs/acme/copilot/billing/seats":
		file = "seats.json"
	case r.URL.Path == "/organizations/acme/settings/billing/ai_credit/usage" && q.Get("day") == "20":
		file = map[string]string{"": "usage_org_2026-11-20.json", "ana-dev": "usage_ana_2026-11-20.json", "bob-dev": "usage_bob_2026-11-20.json"}[q.Get("user")]
	case r.URL.Path == "/organizations/acme/settings/billing/ai_credit/usage":
		file = "usage_empty.json"
	}
	if file == "" {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(filepath.Join(fixtures, file))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(data)
}

func newImporter(t *testing.T, f *fakeAPI) (*Importer, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	var slept []time.Duration
	return &Importer{Version: "0.0.0-test", BaseURL: srv.URL, Client: srv.Client(), Sleep: func(d time.Duration) { slept = append(slept, d) }}, &slept
}

var creds = importers.Credentials{"org": "acme", "token": testToken}

func TestFetch(t *testing.T) {
	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	from := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	events, err := imp.Fetch(context.Background(), creds, from, from.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range events {
		if err := e.Validate(); err != nil {
			t.Errorf("invalid %+v: %v", e, err)
		}
		who := e.Actor.Email
		if who == "" {
			who = string(e.Actor.Kind) + ":" + e.Actor.ExternalID
		}
		got = append(got, fmt.Sprintf("%s %s %s %s %s in=%d out=%d cr=%d cost=%s",
			e.OccurredAt.Format(time.DateOnly), e.Tool, who, e.Model, e.Provider, e.Tokens.Input, e.Tokens.Output, e.Tokens.CacheRead, e.CostReportedUSD))
	}
	slices.Sort(got)
	want := []string{
		// what the users' reports leave over: kept, under the catch-all actor
		"2026-11-20 copilot : claude-sonnet-5 anthropic in=100 out=20 cr=400 cost=0.500000",
		// a public email: linked to the person with that email
		"2026-11-20 copilot ana@example.com claude-sonnet-5 anthropic in=600 out=120 cr=2400 cost=2.000000",
		// no public email: kept by GitHub login for an admin to map
		"2026-11-20 copilot vendor_user:bob-dev claude-sonnet-5 anthropic in=300 out=60 cr=1200 cost=1.000000",
		"2026-11-20 copilot vendor_user:bob-dev gpt-5.4 openai in=500 out=50 cr=0 cost=1.250000",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("events\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// a day without usage costs one request and no per-user requests
	var day21 int
	for _, r := range f.requests {
		if strings.Contains(r, "day=21") {
			day21++
		}
	}
	if day21 != 1 || len(f.requests) != 5 {
		t.Errorf("requests %v", f.requests)
	}
	again, _ := imp.Fetch(context.Background(), creds, from, from.Add(48*time.Hour))
	ids := map[string]bool{}
	for _, e := range events {
		ids[e.EventID] = true
	}
	for _, e := range again {
		if !ids[e.EventID] {
			t.Errorf("unstable id for %s %s", e.Model, e.Actor)
		}
	}
}

func TestFetchCapsDays(t *testing.T) {
	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	to := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	if _, err := imp.Fetch(context.Background(), creds, to.Add(-90*24*time.Hour), to); err != nil {
		t.Fatal(err)
	}
	days := 0
	for _, r := range f.requests {
		if strings.Contains(r, "ai_credit") && !strings.Contains(r, "user=") {
			days++
		}
	}
	if days != maxDays {
		t.Errorf("%d days asked for, want %d", days, maxDays)
	}
}

func TestTestAndRateLimits(t *testing.T) {
	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	if err := imp.Test(context.Background(), creds); err != nil {
		t.Errorf("test: %v", err)
	}
	err := imp.Test(context.Background(), importers.Credentials{"org": "acme", "token": "wrong"})
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), testToken) {
		t.Errorf("bad token: %v", err)
	}
	g := &fakeAPI{status: []int{http.StatusForbidden, http.StatusTooManyRequests}}
	imp2, slept := newImporter(t, g)
	if err := imp2.Test(context.Background(), creds); err != nil {
		t.Errorf("after rate limits: %v", err)
	}
	if len(*slept) != 2 || (*slept)[0] != 3*time.Second {
		t.Errorf("waits %v", *slept)
	}
}

func TestToMoney(t *testing.T) {
	for in, want := range map[string]string{"3.5": "3.500000", "0.0000005": "0.000001", "1.2345674": "1.234567", "-1": "0.000000"} {
		r, _ := new(big.Rat).SetString(in)
		if got := toMoney(r).String(); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
