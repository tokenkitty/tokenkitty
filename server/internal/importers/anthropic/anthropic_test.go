package anthropic

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/server/internal/importers"
)

const fixtures = "../../../../fixtures/anthropic"

const testKey = "sk-ant-admin01-test-secret"

// fakeAPI serves the fixtures and records every request.
type fakeAPI struct {
	mu       sync.Mutex
	requests []*http.Request
	status   []int // statuses to answer before serving fixtures, in order
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r)
	var status int
	if len(f.status) > 0 {
		status, f.status = f.status[0], f.status[1:]
	}
	f.mu.Unlock()

	if r.Header.Get("x-api-key") != testKey {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`)
		return
	}
	if status != 0 {
		w.Header().Set("retry-after", "1")
		w.WriteHeader(status)
		fmt.Fprint(w, `{"type":"error","error":{"type":"overloaded_error","message":"try later"}}`)
		return
	}
	var file string
	switch {
	case r.URL.Path == "/v1/organizations/analytics/usage" && r.URL.Query().Get("page") == "page_two":
		file = "usage_page2.json"
	case r.URL.Path == "/v1/organizations/analytics/usage":
		file = "usage_page1.json"
	case r.URL.Path == "/v1/organizations/analytics/cost":
		file = "cost.json"
	default:
		http.NotFound(w, r)
		return
	}
	b, err := os.ReadFile(filepath.Join(fixtures, file))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func newImporter(t *testing.T, f *fakeAPI) (*Importer, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	var slept []time.Duration
	return &Importer{
		Version: "0.0.0-test",
		BaseURL: srv.URL,
		Client:  srv.Client(),
		Sleep:   func(d time.Duration) { slept = append(slept, d) },
		Now:     func() time.Time { return time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC) },
	}, &slept
}

var creds = importers.Credentials{"api_key": testKey}

func TestFetch(t *testing.T) {
	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	from, to := time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC)
	events, err := imp.Fetch(context.Background(), creds, from, to)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, e := range events {
		if err := e.Validate(); err != nil {
			t.Errorf("invalid event %+v: %v", e, err)
		}
		if e.Source != event.SourceAnthropicAPI || e.Origin != event.OriginAPI || e.Granularity != event.GranularityHourly || e.BillingMode != event.BillingAPI {
			t.Errorf("event fields %+v", e.UsageEvent)
		}
		actor := e.Actor.Email
		if actor == "" {
			actor = string(e.Actor.Kind) + ":" + e.Actor.ExternalID
		}
		cost := "nil"
		if e.CostReportedUSD != nil {
			cost = e.CostReportedUSD.String()
		}
		t := e.Tokens
		got = append(got, fmt.Sprintf("%s %s %s %s in=%d out=%d cr=%d cw=%d cw1h=%d req=%d cost=%s",
			e.OccurredAt.Format("15:04"), e.Tool, actor, e.Model, t.Input, t.Output, t.CacheRead, t.CacheWrite, t.CacheWrite1h, e.Requests, cost))
	}
	slices.Sort(got)
	want := []string{
		// Ana's Claude Code hour: an email actor (lowercased), so it links to her person; $412.80 from 41280 cents
		"09:00 claude_code ana@example.com claude-sonnet-5 in=12000 out=3000 cr=90000 cw=5000 cw1h=1000 req=40 cost=412.800000",
		// plain API usage on an API key: tool other, so it never overrides local Claude Code data
		"09:00 other api_key:apikey_01CiCiCiCiCi claude-haiku-5-5 in=500 out=100 cr=0 cw=0 cw1h=0 req=3 cost=0.123457",
		// a deleted user has no email: kept by user id
		"10:00 claude_code vendor_user:user_01GoneGoneGone claude-opus-5-5 in=800 out=400 cr=5000 cw=200 cw1h=0 req=5 cost=2.500000",
		// a cost row without a model or product (code execution): cost only
		"10:00 other vendor_user:svac_01BotBotBot  in=0 out=0 cr=0 cw=0 cw1h=0 req=0 cost=0.050000",
		// usage without a cost row yet: the server estimates its cost
		"10:00 other vendor_user:svac_01BotBotBot claude-sonnet-5 in=2000 out=700 cr=0 cw=0 cw1h=0 req=7 cost=nil",
		// usage with no attributable identity: the source's catch-all actor
		"11:00 other : claude-sonnet-5 in=100 out=10 cr=0 cw=0 cw1h=0 req=1 cost=nil",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("events\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// the same rows give the same event ids: re-fetching never duplicates
	again, _ := imp.Fetch(context.Background(), creds, from, to)
	ids := func(es []event.ImportedEvent) []string {
		var out []string
		for _, e := range es {
			out = append(out, e.EventID)
		}
		slices.Sort(out)
		return out
	}
	if !slices.Equal(ids(events), ids(again)) || len(slices.Compact(ids(events))) != len(events) {
		t.Error("event ids are not stable and unique")
	}

	// requests: headers, grouping, hourly buckets, both pages, then the cost report
	if len(f.requests) < 3 {
		t.Fatalf("%d requests", len(f.requests))
	}
	r := f.requests[0]
	q := r.URL.Query()
	if r.Header.Get("anthropic-beta") != "analytics-usage-cost-2026-08-24" || r.Header.Get("anthropic-version") != "2026-10-21" ||
		!strings.HasPrefix(r.Header.Get("User-Agent"), "Tokenkitty/") {
		t.Errorf("headers %v", r.Header)
	}
	if q.Get("time_bucket_width") != "1h" || strings.Join(q["group_by[]"], ",") != "actor,product,model" ||
		q.Get("starting_at") != "2026-11-20T00:00:00Z" || q.Get("ending_at") != "2026-11-21T00:00:00Z" || q.Get("limit") != "1000" {
		t.Errorf("query %v", q)
	}
	if f.requests[1].URL.Query().Get("page") != "page_two" || f.requests[2].URL.Path != "/v1/organizations/analytics/cost" {
		t.Errorf("paging: %s %s", f.requests[1].URL, f.requests[2].URL)
	}
}

func TestFetchSplitsLongRanges(t *testing.T) {
	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	// 40 days, starting before the API's first day: clamped to 2026-01-01, then split at 31 days
	from, to := time.Date(2025, 12, 25, 0, 0, 0, 0, time.UTC), time.Date(2026, 2, 3, 0, 0, 0, 0, time.UTC)
	if _, err := imp.Fetch(context.Background(), creds, from, to); err != nil {
		t.Fatal(err)
	}
	var spans []string
	for _, r := range f.requests {
		if r.URL.Path == "/v1/organizations/analytics/usage" && r.URL.Query().Get("page") == "" {
			spans = append(spans, r.URL.Query().Get("starting_at")+".."+r.URL.Query().Get("ending_at"))
		}
	}
	want := []string{"2026-01-01T00:00:00Z..2026-02-01T00:00:00Z", "2026-02-01T00:00:00Z..2026-02-03T00:00:00Z"}
	if !slices.Equal(spans, want) {
		t.Errorf("spans %v, want %v", spans, want)
	}
}

func TestRetries(t *testing.T) {
	cases := []struct {
		name     string
		status   []int
		wantErr  string
		requests int
	}{
		{"rate limited once", []int{429}, "", 4},               // 1 retry, then 2 usage pages + cost
		{"server error twice", []int{500, 503}, "", 5},         // 2 retries
		{"down for good", []int{503, 503, 503, 503}, "503", 4}, // gives up after 4 attempts
		{"bad request", []int{400}, "400", 1},                  // not retried
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeAPI{status: tc.status}
			imp, slept := newImporter(t, f)
			_, err := imp.Fetch(context.Background(), creds, time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC), time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC))
			if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("err %v, want %q", err, tc.wantErr)
			}
			if len(f.requests) != tc.requests {
				t.Errorf("%d requests, want %d", len(f.requests), tc.requests)
			}
			if tc.status[0] == 429 && (len(*slept) == 0 || (*slept)[0] != time.Second) {
				t.Errorf("did not honor retry-after: %v", *slept)
			}
		})
	}
}

func TestTestCredentials(t *testing.T) {
	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	if err := imp.Test(context.Background(), creds); err != nil {
		t.Errorf("good key: %v", err)
	}
	err := imp.Test(context.Background(), importers.Credentials{"api_key": "sk-ant-admin01-wrong"})
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "sk-ant") {
		t.Errorf("bad key: %v", err)
	}
	if q := f.requests[0].URL.Query(); q.Get("limit") != "1" || q.Get("ending_at") != "2026-12-03T12:00:00Z" {
		t.Errorf("test request %v", q)
	}
}

func TestCentsToMoney(t *testing.T) {
	for in, want := range map[string]string{
		"41280.000000": "412.800000",
		"12.345678":    "0.123457", // rounded to the nearest micro-dollar
		"0.000049":     "0.000000",
		"100":          "1.000000",
	} {
		got, err := centsToMoney(in)
		if err != nil || got.String() != want {
			t.Errorf("%s: %s %v, want %s", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "x", "-5"} {
		if _, err := centsToMoney(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
