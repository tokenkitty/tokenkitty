package api

import (
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// ReportStore is what the dashboard reports need from storage.
type ReportStore interface {
	OrgInfo(ctx context.Context) (store.OrgInfo, error)
	Summary(ctx context.Context, f store.Filter) (store.Totals, error)
	Breakdown(ctx context.Context, f store.Filter, dim string, limit int) ([]store.Row, error)
	Timeseries(ctx context.Context, f store.Filter, dim, interval string) ([]store.Row, error)
	Efficiency(ctx context.Context, f store.Filter) ([]store.RepoEfficiency, error)
	TopSessions(ctx context.Context, f store.Filter, limit int) ([]store.Session, error)
}

const (
	defaultDays     = 30
	maxRangeDays    = 731
	maxFilterValues = 100
	maxFilterLen    = 512
	defaultLimit    = 50
	maxLimit        = 500
	// noPerson matches nobody: the scope of a self user with no linked person.
	noPerson = "none"
)

var (
	uuidRe      = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	billingMode = map[string]bool{"api": true, "subscription": true, "seat": true, "unknown": true}
)

// report is a parsed request: its filter, and the org facts every response repeats.
type report struct {
	filter store.Filter
	org    store.OrgInfo
}

// parseReport reads the common filters. Dates are in the org's reporting time
// zone; without them the last 30 days, today included, are used. A user with
// the self role only ever sees their own person.
func parseReport(o Options, w http.ResponseWriter, r *http.Request) (report, bool) {
	org, err := o.Reports.OrgInfo(r.Context())
	if err != nil {
		o.Logger.Error("load org failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "report failed")
		return report{}, false
	}
	loc, err := time.LoadLocation(org.ReportingTZ)
	if err != nil {
		loc = time.UTC
	}
	f, field, problem := parseFilter(r.URL.Query(), time.Now().In(loc))
	if field != "" {
		writeFieldError(w, field, problem)
		return report{}, false
	}
	if u := userFrom(r.Context()); u.Role == store.RoleSelf {
		f.People = []string{noPerson}
		if u.PersonID != "" {
			f.People = []string{u.PersonID}
		}
	}
	return report{filter: f, org: org}, true
}

func parseFilter(q url.Values, now time.Time) (f store.Filter, field, problem string) {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	to, from := today, today.AddDate(0, 0, -(defaultDays-1))
	if v := q.Get("to"); v != "" {
		d, err := time.Parse(time.DateOnly, v)
		if err != nil {
			return f, "to", "must be a date such as 2026-11-30"
		}
		to = d
		if q.Get("from") == "" {
			from = to.AddDate(0, 0, -(defaultDays - 1))
		}
	}
	if v := q.Get("from"); v != "" {
		d, err := time.Parse(time.DateOnly, v)
		if err != nil {
			return f, "from", "must be a date such as 2026-11-01"
		}
		from = d
	}
	if to.Before(from) {
		return f, "to", "must not be before from"
	}
	if to.Sub(from) >= maxRangeDays*24*time.Hour {
		return f, "from", fmt.Sprintf("the range is longer than %d days", maxRangeDays)
	}
	f.From, f.To = from.Format(time.DateOnly), to.Format(time.DateOnly)

	lists := []struct {
		name  string
		dst   *[]string
		valid func(string) bool
		want  string
	}{
		{"tool", &f.Tools, nil, ""},
		{"team_id", &f.Teams, uuidRe.MatchString, "must be team ids"},
		{"person_id", &f.People, validPersonKey, "must be person ids, or actor:<id> for an unassigned actor"},
		{"repo", &f.Repos, nil, ""},
		{"model", &f.Models, nil, ""},
		{"billing_mode", &f.BillingModes, func(s string) bool { return billingMode[s] }, "must be api, subscription, seat or unknown"},
	}
	for _, l := range lists {
		values := append(q[l.name], q[l.name+"[]"]...)
		if len(values) > maxFilterValues {
			return f, l.name, fmt.Sprintf("at most %d values", maxFilterValues)
		}
		for _, v := range values {
			if len(v) > maxFilterLen || (l.valid != nil && !l.valid(v)) {
				problem := l.want
				if problem == "" {
					problem = fmt.Sprintf("values must be at most %d characters", maxFilterLen)
				}
				return f, l.name, problem
			}
		}
		*l.dst = values
	}
	return f, "", ""
}

func validPersonKey(s string) bool {
	return uuidRe.MatchString(strings.TrimPrefix(s, "actor:"))
}

// rangeJSON is repeated in every report response.
func (rep report) rangeJSON() map[string]any {
	// days before a time zone rebuild keep their old boundaries
	warn := rep.org.RollupRebuiltFrom != nil && rep.filter.From < rep.org.RollupRebuiltFrom.Format(time.DateOnly)
	return map[string]any{
		"from": rep.filter.From, "to": rep.filter.To,
		"reporting_tz": rep.org.ReportingTZ, "boundary_warning": warn,
	}
}

type tokensJSON struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	Reasoning  int64 `json:"reasoning"`
}

func toTokensJSON(t store.Tokens) tokensJSON {
	return tokensJSON{Input: t.Input, Output: t.Output, CacheRead: t.CacheRead, CacheWrite: t.CacheWrite, Reasoning: t.Reasoning}
}

func reportFailed(o Options, w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrBadQuery) {
		writeError(w, http.StatusBadRequest, "invalid_field", "unknown dimension or interval")
		return
	}
	o.Logger.Error("report failed", "err", err)
	writeError(w, http.StatusInternalServerError, "internal", "report failed")
}

// summaryHandler serves GET /api/v1/summary: totals for the range and for the
// period of the same length just before it.
func summaryHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rep, ok := parseReport(o, w, r)
		if !ok {
			return
		}
		cur, err := o.Reports.Summary(r.Context(), rep.filter)
		if err != nil {
			reportFailed(o, w, err)
			return
		}
		prevFilter := rep.filter
		from, _ := time.Parse(time.DateOnly, rep.filter.From)
		to, _ := time.Parse(time.DateOnly, rep.filter.To)
		days := int(to.Sub(from).Hours()/24) + 1
		prevFilter.To = from.AddDate(0, 0, -1).Format(time.DateOnly)
		prevFilter.From = from.AddDate(0, 0, -days).Format(time.DateOnly)
		prev, err := o.Reports.Summary(r.Context(), prevFilter)
		if err != nil {
			reportFailed(o, w, err)
			return
		}
		out := rep.rangeJSON()
		out["cost_real_usd"] = cur.CostRealUSD
		out["cost_api_equivalent_usd"] = cur.CostAPIEquivalentUSD
		out["cost_estimated_share"] = cur.EstimatedShare
		out["tokens"] = toTokensJSON(cur.Tokens)
		out["sessions"] = cur.Sessions
		out["active_people"] = cur.ActivePeople
		out["unpriced_events"] = cur.UnpricedEvents
		out["cost_plan_fees_usd"] = cur.CostPlanFeesUSD
		unpriced := cur.UnpricedPlans
		if unpriced == nil {
			unpriced = []string{}
		}
		out["unpriced_plans"] = unpriced
		out["previous"] = map[string]any{
			"from": prevFilter.From, "to": prevFilter.To,
			"cost_real_usd": prev.CostRealUSD, "cost_api_equivalent_usd": prev.CostAPIEquivalentUSD,
			"tokens": toTokensJSON(prev.Tokens), "sessions": prev.Sessions, "active_people": prev.ActivePeople,
		}
		writeJSON(w, http.StatusOK, out)
	}
}

type pointJSON struct {
	Period               string     `json:"period"`
	Key                  string     `json:"key"`
	Label                string     `json:"label"`
	CostRealUSD          string     `json:"cost_real_usd"`
	CostAPIEquivalentUSD string     `json:"cost_api_equivalent_usd"`
	Tokens               tokensJSON `json:"tokens"`
}

// timeseriesHandler serves GET /api/v1/timeseries?interval=day|week&group_by=<dimension>.
func timeseriesHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		interval := q.Get("interval")
		if interval == "" {
			interval = store.IntervalDay
		}
		if interval != store.IntervalDay && interval != store.IntervalWeek {
			writeFieldError(w, "interval", "must be day or week")
			return
		}
		groupBy := q.Get("group_by")
		if groupBy != "" && !store.ValidDimension(groupBy) {
			writeFieldError(w, "group_by", "must be person, team, repo, model or tool")
			return
		}
		rep, ok := parseReport(o, w, r)
		if !ok {
			return
		}
		rows, err := o.Reports.Timeseries(r.Context(), rep.filter, groupBy, interval)
		if err != nil {
			reportFailed(o, w, err)
			return
		}
		points := make([]pointJSON, 0, len(rows))
		for _, row := range rows {
			points = append(points, pointJSON{
				Period: row.Period, Key: row.Key, Label: row.Label,
				CostRealUSD: row.CostRealUSD, CostAPIEquivalentUSD: row.CostAPIEquivalentUSD, Tokens: toTokensJSON(row.Tokens),
			})
		}
		out := rep.rangeJSON()
		out["interval"] = interval
		out["group_by"] = groupBy
		out["points"] = points
		writeJSON(w, http.StatusOK, out)
	}
}

type breakdownRowJSON struct {
	Key                  string     `json:"key"`
	Label                string     `json:"label"`
	CostRealUSD          string     `json:"cost_real_usd"`
	CostAPIEquivalentUSD string     `json:"cost_api_equivalent_usd"`
	Share                float64    `json:"share"`
	Tokens               tokensJSON `json:"tokens"`
	Sessions             int64      `json:"sessions"`
	// parts of the real cost: our estimate from list prices, and plan fees; the rest was billed by the vendor
	CostEstimatedUSD string `json:"cost_estimated_usd"`
	CostPlanFeesUSD  string `json:"cost_plan_fees_usd"`
}

// breakdown runs a breakdown request and returns its rows with their share of
// the range's total cost (real plus API-equivalent).
func breakdown(o Options, w http.ResponseWriter, r *http.Request) (report, string, []breakdownRowJSON, store.Totals, bool) {
	q := r.URL.Query()
	dim := q.Get("dimension")
	if !store.ValidDimension(dim) {
		writeFieldError(w, "dimension", "must be person, team, repo, model or tool")
		return report{}, "", nil, store.Totals{}, false
	}
	limit := defaultLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > maxLimit {
			writeFieldError(w, "limit", fmt.Sprintf("must be a number from 1 to %d", maxLimit))
			return report{}, "", nil, store.Totals{}, false
		}
		limit = n
	}
	rep, ok := parseReport(o, w, r)
	if !ok {
		return report{}, "", nil, store.Totals{}, false
	}
	rows, err := o.Reports.Breakdown(r.Context(), rep.filter, dim, limit)
	if err == nil {
		var totals store.Totals
		totals, err = o.Reports.Summary(r.Context(), rep.filter)
		if err == nil {
			total := money(totals.CostRealUSD) + money(totals.CostAPIEquivalentUSD)
			out := make([]breakdownRowJSON, 0, len(rows))
			for _, row := range rows {
				share := 0.0
				if total > 0 {
					share = float64(money(row.CostRealUSD)+money(row.CostAPIEquivalentUSD)) / float64(total)
				}
				out = append(out, breakdownRowJSON{
					Key: row.Key, Label: row.Label, CostRealUSD: row.CostRealUSD, CostAPIEquivalentUSD: row.CostAPIEquivalentUSD,
					Share: float64(int64(share*10000+0.5)) / 10000, Tokens: toTokensJSON(row.Tokens), Sessions: row.Sessions,
					CostEstimatedUSD: zeroIfEmpty(row.CostEstimatedUSD), CostPlanFeesUSD: zeroIfEmpty(row.CostPlanFeesUSD),
				})
			}
			return rep, dim, out, totals, true
		}
	}
	reportFailed(o, w, err)
	return report{}, "", nil, store.Totals{}, false
}

func zeroIfEmpty(s string) string {
	if s == "" {
		return "0.000000"
	}
	return s
}

// money parses a 6-decimal amount into micro-dollars; malformed input is 0.
func money(s string) int64 {
	whole, frac, _ := strings.Cut(s, ".")
	frac = (frac + "000000")[:6]
	w, err1 := strconv.ParseInt(whole, 10, 64)
	f, err2 := strconv.ParseInt(frac, 10, 64)
	if err1 != nil || err2 != nil {
		return 0
	}
	if strings.HasPrefix(whole, "-") {
		return w*1_000_000 - f
	}
	return w*1_000_000 + f
}

// breakdownHandler serves GET /api/v1/breakdown?dimension=<dimension>&limit=50.
func breakdownHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rep, dim, rows, totals, ok := breakdown(o, w, r)
		if !ok {
			return
		}
		out := rep.rangeJSON()
		out["dimension"] = dim
		out["rows"] = rows
		out["total"] = map[string]string{"cost_real_usd": totals.CostRealUSD, "cost_api_equivalent_usd": totals.CostAPIEquivalentUSD}
		writeJSON(w, http.StatusOK, out)
	}
}

// exportHandler serves GET /api/v1/export.csv?dimension=<dimension>: a
// breakdown as CSV.
func exportHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if v := r.URL.Query().Get("view"); v != "" && v != "breakdown" {
			writeFieldError(w, "view", "must be breakdown")
			return
		}
		rep, dim, rows, _, ok := breakdown(o, w, r)
		if !ok {
			return
		}
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="tokenkitty-%s-%s-to-%s.csv"`, dim, rep.filter.From, rep.filter.To))
		cw := csv.NewWriter(w)
		_ = cw.Write([]string{dim, "label", "cost_real_usd", "cost_api_equivalent_usd", "share",
			"input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "reasoning_tokens", "sessions"})
		for _, row := range rows {
			_ = cw.Write([]string{
				csvCell(row.Key), csvCell(row.Label), row.CostRealUSD, row.CostAPIEquivalentUSD, strconv.FormatFloat(row.Share, 'f', 4, 64),
				strconv.FormatInt(row.Tokens.Input, 10), strconv.FormatInt(row.Tokens.Output, 10),
				strconv.FormatInt(row.Tokens.CacheRead, 10), strconv.FormatInt(row.Tokens.CacheWrite, 10),
				strconv.FormatInt(row.Tokens.Reasoning, 10), strconv.FormatInt(row.Sessions, 10),
			})
		}
		cw.Flush()
	}
}

// csvCell stops a spreadsheet from running a text value as a formula: values
// starting with = + - @ or a control character get a leading apostrophe.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}
