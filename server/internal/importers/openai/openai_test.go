package openai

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
	fixtures = "../../../../fixtures/openai"
	adminKey = "sk-admin-test-secret"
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
	if r.Header.Get("Authorization") != "Bearer "+adminKey {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":{"message":"Incorrect API key provided","type":"invalid_request_error"}}`)
		return
	}
	if status != 0 {
		w.Header().Set("retry-after", "1")
		w.WriteHeader(status)
		fmt.Fprint(w, `{"error":{"message":"Rate limit reached"}}`)
		return
	}
	var file string
	switch {
	case r.URL.Path == "/v1/organization/users":
		file = "users.json"
	case r.URL.Path == "/v1/organization/costs" && r.URL.Query().Get("page") == "page_two":
		file = "costs_page2.json"
	case r.URL.Path == "/v1/organization/costs":
		file = "costs_page1.json"
	default:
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

var creds = importers.Credentials{"admin_key": adminKey, "codex_keys": " key_codex1 , key_unused"}

func TestFetch(t *testing.T) {
	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	from := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
	events, err := imp.Fetch(context.Background(), creds, from, from.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	ids := map[string]bool{}
	for _, e := range events {
		if err := e.Validate(); err != nil {
			t.Errorf("invalid %+v: %v", e, err)
		}
		ids[e.EventID] = true
		who := e.Actor.Email
		if who == "" {
			who = string(e.Actor.Kind) + ":" + e.Actor.ExternalID
		}
		got = append(got, fmt.Sprintf("%s %s %s %q in=%d out=%d cr=%d cost=%s",
			e.OccurredAt.Format(time.DateOnly), e.Tool, who, e.Model, e.Tokens.Input, e.Tokens.Output, e.Tokens.CacheRead, e.CostReportedUSD))
	}
	slices.Sort(got)
	want := []string{
		// a key listed as Codex: tool codex, so it reconciles with local Codex usage
		"2026-11-20 codex ana@example.com \"gpt-5.4\" in=100000 out=10000 cr=50000 cost=0.412500",
		// the same person on another key: tool other, a separate row
		"2026-11-20 other ana@example.com \"gpt-5.4\" in=2000 out=0 cr=0 cost=0.005000",
		// a user without email; 3 x 1000_tokens
		"2026-11-20 other vendor_user:user_svc \"gpt-6-sol\" in=0 out=3000 cr=0 cost=0.030000",
		// no user: the API key; a non-token line item has cost only
		"2026-11-21 other api_key:key_y9 \"\" in=0 out=0 cr=0 cost=0.010000",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("events\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(ids) != len(events) {
		t.Error("events share ids")
	}
	var costs []string
	for _, r := range f.requests {
		if strings.HasPrefix(r, "/v1/organization/costs") {
			costs = append(costs, r)
		}
	}
	if len(costs) != 2 || !strings.Contains(costs[0], "group_by=user_id&group_by=api_key_id&group_by=line_item") ||
		!strings.Contains(costs[0], "start_time=1795132800") || !strings.Contains(costs[0], "end_time=1795305600") ||
		!strings.Contains(costs[1], "page=page_two") {
		t.Errorf("cost requests %v", costs)
	}
}

func TestTestAndRetries(t *testing.T) {
	imp, _ := newImporter(t, &fakeAPI{})
	if err := imp.Test(context.Background(), creds); err != nil {
		t.Errorf("test: %v", err)
	}
	err := imp.Test(context.Background(), importers.Credentials{"admin_key": "sk-admin-wrong"})
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "sk-admin") {
		t.Errorf("bad key: %v", err)
	}
	imp2, slept := newImporter(t, &fakeAPI{status: []int{429, 500}})
	if err := imp2.Test(context.Background(), creds); err != nil || len(*slept) != 2 || (*slept)[0] != time.Second {
		t.Errorf("retries: %v %v", err, *slept)
	}
}

func TestToMoney(t *testing.T) {
	for in, want := range map[string]string{"0.4125": "0.412500", "0.0000005": "0.000001", "-0.5": "0.000000"} {
		r, _ := new(big.Rat).SetString(in)
		if got := toMoney(r).String(); got != want {
			t.Errorf("%s: %s, want %s", in, got, want)
		}
	}
}
