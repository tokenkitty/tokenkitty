package cursor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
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
	fixtures = "../../../../fixtures/cursor"
	testKey  = "key_cursor_admin_test_secret"
)

type fakeAPI struct {
	mu     sync.Mutex
	bodies []map[string]any
	paths  []string
	status []int
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	user, pass, ok := r.BasicAuth()
	b, _ := io.ReadAll(r.Body)
	var body map[string]any
	_ = json.Unmarshal(b, &body)
	f.mu.Lock()
	f.paths = append(f.paths, r.Method+" "+r.URL.Path)
	f.bodies = append(f.bodies, body)
	var status int
	if len(f.status) > 0 {
		status, f.status = f.status[0], f.status[1:]
	}
	f.mu.Unlock()

	if !ok || user != testKey || pass != "" {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"Unauthorized"}`)
		return
	}
	if status != 0 {
		w.Header().Set("Retry-After", "2")
		w.WriteHeader(status)
		fmt.Fprint(w, `{"error":"slow down"}`)
		return
	}
	var file string
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/teams/members":
		file = "members.json"
	case r.Method == http.MethodPost && r.URL.Path == "/teams/filtered-usage-events" && body["page"] == float64(2):
		file = "events_page2.json"
	case r.Method == http.MethodPost && r.URL.Path == "/teams/filtered-usage-events":
		file = "events_page1.json"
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

var creds = importers.Credentials{"api_key": testKey}

func TestFetch(t *testing.T) {
	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	from := time.Date(2025, 11, 20, 0, 0, 0, 0, time.UTC)
	events, err := imp.Fetch(context.Background(), creds, from, from.Add(24*time.Hour))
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
		tok := e.Tokens
		got = append(got, fmt.Sprintf("%s %s %s %s %s repo=%q in=%d out=%d cw=%d cr=%d cost=%s",
			e.OccurredAt.Format("15:04:05"), who, e.Model, e.Provider, e.BillingMode, e.Repo, tok.Input, tok.Output, tok.CacheWrite, tok.CacheRead, e.CostReportedUSD))
	}
	want := []string{
		"09:30:00 developer@company.com claude-4.5-sonnet anthropic api repo=\"\" in=126 out=450 cw=6112 cr=11964 cost=0.213623",
		// the same time, person, session and model again: a separate request, kept apart
		"09:30:00 developer@company.com claude-4.5-sonnet anthropic api repo=\"\" in=10 out=20 cw=0 cr=0 cost=0.015000",
		// covered by the Business seat: API-equivalent value, not real cost
		"09:13:20 admin@company.com claude-4-sonnet-thinking anthropic seat repo=\"\" in=0 out=0 cw=0 cr=0 cost=0.080000",
		"08:56:40 vendor_user:sa_abc123 composer-2 cursor api repo=\"\" in=1000 out=200 cw=0 cr=500 cost=0.030000",
		// a Bugbot review names its repo; 2.123456789 cents rounds to $0.021235
		"08:40:00 reviewer@company.com gpt-5.4 openai api repo=\"github.com/your-org/your-repo\" in=3000 out=400 cw=0 cr=0 cost=0.021235",
		"08:23:20 developer@company.com grok-build-1 other api repo=\"\" in=50 out=5 cw=0 cr=0 cost=0.000000",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("events\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(ids) != len(events) {
		t.Errorf("%d events share ids", len(events)-len(ids))
	}
	again, _ := imp.Fetch(context.Background(), creds, from, from.Add(24*time.Hour))
	for _, e := range again {
		if !ids[e.EventID] {
			t.Errorf("re-fetch gives a new id for %s", e.OccurredAt)
		}
	}

	// two pages; inclusive bounds end one millisecond before the window
	if len(f.bodies) < 2 || f.bodies[0]["startDate"] != float64(from.UnixMilli()) || f.bodies[0]["endDate"] != float64(from.Add(24*time.Hour).UnixMilli()-1) ||
		f.bodies[0]["pageSize"] != float64(1000) || f.bodies[1]["page"] != float64(2) {
		t.Errorf("requests %v", f.bodies)
	}
}

func TestFetchWindows(t *testing.T) {
	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	from := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	if _, err := imp.Fetch(context.Background(), creds, from, from.Add(10*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	var starts []float64
	for _, b := range f.bodies {
		if b["page"] == float64(1) {
			starts = append(starts, b["startDate"].(float64))
		}
	}
	want := []float64{float64(from.UnixMilli()), float64(from.Add(7 * 24 * time.Hour).UnixMilli())}
	if !slices.Equal(starts, want) {
		t.Errorf("windows start at %v, want %v", starts, want)
	}
}

func TestTestAndErrors(t *testing.T) {
	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	if err := imp.Test(context.Background(), creds); err != nil || f.paths[0] != "GET /teams/members" {
		t.Errorf("test: %v %v", err, f.paths)
	}
	err := imp.Test(context.Background(), importers.Credentials{"api_key": "wrong"})
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), testKey) {
		t.Errorf("bad key: %v", err)
	}

	g := &fakeAPI{status: []int{429, 503}}
	imp2, slept := newImporter(t, g)
	from := time.Date(2025, 11, 20, 0, 0, 0, 0, time.UTC)
	if _, err := imp2.Fetch(context.Background(), creds, from, from.Add(time.Hour)); err != nil {
		t.Fatalf("after retries: %v", err)
	}
	if len(*slept) != 2 || (*slept)[0] != 2*time.Second {
		t.Errorf("waits %v, want Retry-After honored", *slept)
	}
}

func TestCentsToMoney(t *testing.T) {
	for in, want := range map[string]string{"21.36232": "0.213623", "8": "0.080000", "0": "0.000000", "2.123456789": "0.021235", "0.00005": "0.000001"} {
		if got, err := centsToMoney(in); err != nil || got.String() != want {
			t.Errorf("%s: %s %v, want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "x", "-1"} {
		if _, err := centsToMoney(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
