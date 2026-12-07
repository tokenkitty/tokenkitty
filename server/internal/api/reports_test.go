package api

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

type fakeReports struct {
	filters []store.Filter // every filter received, in order
	rows    []store.Row
	totals  store.Totals
	org     store.OrgInfo
	eff     []store.RepoEfficiency
	sess    []store.Session
	limit   int
}

func (f *fakeReports) TopSessions(_ context.Context, flt store.Filter, limit int) ([]store.Session, error) {
	f.filters = append(f.filters, flt)
	f.limit = limit
	return f.sess, nil
}

func (f *fakeReports) Efficiency(_ context.Context, flt store.Filter) ([]store.RepoEfficiency, error) {
	f.filters = append(f.filters, flt)
	return f.eff, nil
}

func (f *fakeReports) OrgInfo(context.Context) (store.OrgInfo, error) { return f.org, nil }

func (f *fakeReports) Summary(_ context.Context, flt store.Filter) (store.Totals, error) {
	f.filters = append(f.filters, flt)
	return f.totals, nil
}

func (f *fakeReports) Breakdown(_ context.Context, flt store.Filter, dim string, limit int) ([]store.Row, error) {
	f.filters = append(f.filters, flt)
	if len(f.rows) > limit {
		return f.rows[:limit], nil
	}
	return f.rows, nil
}

func (f *fakeReports) Timeseries(_ context.Context, flt store.Filter, dim, interval string) ([]store.Row, error) {
	f.filters = append(f.filters, flt)
	return f.rows, nil
}

const (
	adminToken = "tk_ses_admin"
	selfToken  = "tk_ses_self"
	loneToken  = "tk_ses_lone" // a self user with no linked person
	personA    = "0192f0c4-0000-7000-8000-00000000000a"
	teamA      = "0192f0c4-0000-7000-8000-0000000000aa"
)

func reportHandler(r *fakeReports) http.Handler {
	u := newFakeUsers()
	u.users["lone@example.com"] = store.User{ID: "u4", Email: "lone@example.com", Role: store.RoleSelf}
	u.sessions[auth.Hash(adminToken)] = "admin@example.com"
	u.sessions[auth.Hash(selfToken)] = "dev@example.com"
	u.sessions[auth.Hash(loneToken)] = "lone@example.com"
	return NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil }, Users: u, Reports: r})
}

func getAs(h http.Handler, token, path string) *httptest.ResponseRecorder {
	return get(h, path, &http.Cookie{Name: sessionCookie, Value: token})
}

func TestParseFilter(t *testing.T) {
	now := time.Date(2026, 12, 1, 23, 30, 0, 0, time.FixedZone("EAT", 3*3600))
	cases := []struct {
		name  string
		query string
		want  store.Filter
		bad   string // field named in the error
	}{
		{name: "defaults to the last 30 days", query: "", want: store.Filter{From: "2026-11-02", To: "2026-12-01"}},
		{name: "to only", query: "to=2026-10-31", want: store.Filter{From: "2026-10-02", To: "2026-10-31"}},
		{name: "from only", query: "from=2026-11-15", want: store.Filter{From: "2026-11-15", To: "2026-12-01"}},
		{name: "lists in both spellings", query: "from=2026-11-01&to=2026-11-30&tool=codex&tool[]=claude_code&team_id=" + teamA +
			"&person_id=" + personA + "&person_id[]=actor:" + personA + "&repo=github.com/acme/api&model=gpt-5.4&billing_mode=subscription",
			want: store.Filter{From: "2026-11-01", To: "2026-11-30", Tools: []string{"codex", "claude_code"}, Teams: []string{teamA},
				People: []string{personA, "actor:" + personA}, Repos: []string{"github.com/acme/api"}, Models: []string{"gpt-5.4"},
				BillingModes: []string{"subscription"}}},
		{name: "bad from", query: "from=yesterday", bad: "from"},
		{name: "bad to", query: "to=2026-13-01", bad: "to"},
		{name: "to before from", query: "from=2026-11-02&to=2026-11-01", bad: "to"},
		{name: "range too long", query: "from=2024-01-01&to=2026-11-30", bad: "from"},
		{name: "bad team id", query: "team_id=platform", bad: "team_id"},
		{name: "bad person key", query: "person_id=actor:bob", bad: "person_id"},
		{name: "bad billing mode", query: "billing_mode=free", bad: "billing_mode"},
		{name: "long value", query: "repo=" + strings.Repeat("a", maxFilterLen+1), bad: "repo"},
		{name: "too many values", query: strings.Repeat("model=m&", maxFilterValues+1), bad: "model"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, _ := url.ParseQuery(tc.query)
			got, field, problem := parseFilter(q, now)
			if field != tc.bad {
				t.Fatalf("field %q (%s), want %q", field, problem, tc.bad)
			}
			if tc.bad == "" && !reflect.DeepEqual(got, tc.want) {
				t.Errorf("filter\n%+v\nwant\n%+v", got, tc.want)
			}
		})
	}
}

func TestReportsNeedSignIn(t *testing.T) {
	h := reportHandler(&fakeReports{})
	for _, p := range []string{"/api/v1/summary", "/api/v1/timeseries", "/api/v1/breakdown?dimension=person", "/api/v1/export.csv?dimension=person"} {
		if rec := get(h, p, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d", p, rec.Code)
		}
	}
}

func TestSelfUserSeesOnlyThemselves(t *testing.T) {
	cases := []struct {
		token string
		want  []string
	}{
		{adminToken, []string{personA}},
		{selfToken, []string{"p2"}}, // their own person, whatever they ask for
		{loneToken, []string{noPerson}},
	}
	for _, tc := range cases {
		r := &fakeReports{org: store.OrgInfo{ReportingTZ: "UTC"}}
		rec := getAs(reportHandler(r), tc.token, "/api/v1/breakdown?dimension=repo&person_id="+personA)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", tc.token, rec.Code, rec.Body)
		}
		for _, f := range r.filters {
			if !reflect.DeepEqual(f.People, tc.want) {
				t.Errorf("%s: people %v, want %v", tc.token, f.People, tc.want)
			}
		}
	}
}

func TestMeIncludesOrg(t *testing.T) {
	r := &fakeReports{org: store.OrgInfo{Name: "Acme", ReportingTZ: "Europe/Berlin"}}
	rec := getAs(reportHandler(r), adminToken, "/api/v1/me")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"org":{"name":"Acme","reporting_tz":"Europe/Berlin"}`) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestSummaryEndpoint(t *testing.T) {
	rebuilt := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	share := 0.25
	r := &fakeReports{
		org: store.OrgInfo{ReportingTZ: "Africa/Addis_Ababa", RollupRebuiltFrom: &rebuilt},
		totals: store.Totals{CostRealUSD: "12.500000", CostAPIEquivalentUSD: "3.000000", EstimatedShare: &share,
			Tokens: store.Tokens{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4, Reasoning: 1}, Sessions: 7, ActivePeople: 2, UnpricedEvents: 1},
	}
	rec := getAs(reportHandler(r), adminToken, "/api/v1/summary?from=2026-11-01&to=2026-11-30&tool=codex")
	if rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]any{
		"from": "2026-11-01", "to": "2026-11-30", "reporting_tz": "Africa/Addis_Ababa", "boundary_warning": true,
		"cost_real_usd": "12.500000", "cost_api_equivalent_usd": "3.000000", "cost_estimated_share": 0.25,
		"sessions": 7.0, "active_people": 2.0, "unpriced_events": 1.0,
	} {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}
	prev, _ := got["previous"].(map[string]any)
	if prev["from"] != "2026-10-02" || prev["to"] != "2026-10-31" {
		t.Errorf("previous period %v", prev)
	}
	// the previous period keeps the other filters
	if len(r.filters) != 2 || !reflect.DeepEqual(r.filters[1].Tools, []string{"codex"}) {
		t.Errorf("filters %+v", r.filters)
	}
	if tok, _ := got["tokens"].(map[string]any); tok["cache_write"] != 4.0 || tok["reasoning"] != 1.0 {
		t.Errorf("tokens %v", got["tokens"])
	}
}

func TestBreakdownEndpoint(t *testing.T) {
	r := &fakeReports{
		org:    store.OrgInfo{ReportingTZ: "UTC"},
		totals: store.Totals{CostRealUSD: "8.000000", CostAPIEquivalentUSD: "2.000000"},
		rows: []store.Row{
			{Key: "a", Label: "Ana", CostRealUSD: "6.000000", CostAPIEquivalentUSD: "2.000000", Sessions: 3},
			{Key: "b", Label: "Bob", CostRealUSD: "2.000000", CostAPIEquivalentUSD: "0.000000", Sessions: 1},
		},
	}
	h := reportHandler(r)
	rec := getAs(h, adminToken, "/api/v1/breakdown?dimension=person")
	var got struct {
		Rows []breakdownRowJSON `json:"rows"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(got.Rows) != 2 || got.Rows[0].Share != 0.8 || got.Rows[1].Share != 0.2 || got.Rows[0].Sessions != 3 {
		t.Errorf("rows %+v", got.Rows)
	}
	if rec := getAs(h, adminToken, "/api/v1/breakdown?dimension=person&limit=1"); !strings.Contains(rec.Body.String(), `"Ana"`) || strings.Contains(rec.Body.String(), `"Bob"`) {
		t.Errorf("limit 1: %s", rec.Body)
	}
	for _, q := range []string{"dimension=source", "", "dimension=person&limit=0", "dimension=person&limit=501", "dimension=person&limit=x"} {
		if rec := getAs(h, adminToken, "/api/v1/breakdown?"+q); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: %d", q, rec.Code)
		}
	}
}

func TestTimeseriesEndpoint(t *testing.T) {
	r := &fakeReports{org: store.OrgInfo{ReportingTZ: "UTC"}, rows: []store.Row{
		{Period: "2026-11-02", Key: "codex", Label: "codex", CostRealUSD: "1.000000", CostAPIEquivalentUSD: "0.000000"},
	}}
	h := reportHandler(r)
	rec := getAs(h, adminToken, "/api/v1/timeseries?interval=week&group_by=tool")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"period":"2026-11-02"`) || !strings.Contains(rec.Body.String(), `"interval":"week"`) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	for _, q := range []string{"interval=month", "group_by=source"} {
		if rec := getAs(h, adminToken, "/api/v1/timeseries?"+q); rec.Code != http.StatusBadRequest {
			t.Errorf("%q: %d", q, rec.Code)
		}
	}
}

func TestExportCSV(t *testing.T) {
	r := &fakeReports{
		org:    store.OrgInfo{ReportingTZ: "UTC"},
		totals: store.Totals{CostRealUSD: "3.000000", CostAPIEquivalentUSD: "0.000000"},
		rows: []store.Row{
			{Key: "github.com/acme/api", Label: "github.com/acme/api", CostRealUSD: "2.000000", CostAPIEquivalentUSD: "0.000000",
				Tokens: store.Tokens{Input: 10}, Sessions: 2},
			{Key: "=HYPERLINK(\"x\")", Label: "+cmd", CostRealUSD: "1.000000", CostAPIEquivalentUSD: "0.000000"},
		},
	}
	rec := getAs(reportHandler(r), adminToken, "/api/v1/export.csv?view=breakdown&dimension=repo&from=2026-11-01&to=2026-11-30")
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/csv") ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), "tokenkitty-repo-2026-11-01-to-2026-11-30.csv") {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	records, err := csv.NewReader(rec.Body).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"repo", "label", "cost_real_usd", "cost_api_equivalent_usd", "share", "input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "reasoning_tokens", "sessions"},
		{"github.com/acme/api", "github.com/acme/api", "2.000000", "0.000000", "0.6667", "10", "0", "0", "0", "0", "2"},
		{"'=HYPERLINK(\"x\")", "'+cmd", "1.000000", "0.000000", "0.3333", "0", "0", "0", "0", "0", "0"},
	}
	if !reflect.DeepEqual(records, want) {
		t.Errorf("csv\n%v\nwant\n%v", records, want)
	}
	if rec := getAs(reportHandler(r), adminToken, "/api/v1/export.csv?view=sessions&dimension=repo"); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown view: %d", rec.Code)
	}
}

func TestMoney(t *testing.T) {
	for in, want := range map[string]int64{"0.000000": 0, "12.345600": 12_345_600, "3": 3_000_000, "0.5": 500_000, "x": 0, "-1.250000": -1_250_000} {
		if got := money(in); got != want {
			t.Errorf("money(%q) = %d, want %d", in, got, want)
		}
	}
}
