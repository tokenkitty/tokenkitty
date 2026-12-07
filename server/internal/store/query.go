package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Filter selects dashboard data. From and To are inclusive dates
// (YYYY-MM-DD) in the org's reporting time zone. Empty lists match everything.
type Filter struct {
	From, To string
	Tools    []string
	// Teams are team ids.
	Teams []string
	// People are person keys from cost_daily_effective: a person id, or
	// "actor:<id>" for an actor with no person.
	People       []string
	Repos        []string
	Models       []string
	BillingModes []string
}

// OrgInfo describes the organization for reports.
type OrgInfo struct {
	Name        string
	ReportingTZ string
	// RollupRebuiltFrom is the first day counted in the current time zone,
	// after a time zone change; earlier days keep their old boundaries.
	RollupRebuiltFrom *time.Time
}

// OrgInfo returns the organization's name and reporting time zone.
func (s *Store) OrgInfo(ctx context.Context) (OrgInfo, error) {
	var o OrgInfo
	err := s.db.QueryRow(ctx, `SELECT name, reporting_tz, rollup_rebuilt_from FROM orgs WHERE id = $1`, s.orgID).
		Scan(&o.Name, &o.ReportingTZ, &o.RollupRebuiltFrom)
	return o, err
}

// Totals are the summed figures for a filter. Money is a decimal string with
// 6 places, from cost_daily_effective (D6).
type Totals struct {
	CostRealUSD          string
	CostAPIEquivalentUSD string
	// EstimatedShare is the part of CostRealUSD whose basis is our estimate,
	// from 0 to 1; nil when there is no real cost.
	EstimatedShare *float64
	Tokens         Tokens
	Sessions       int64
	ActivePeople   int64
	// UnpricedEvents counts events with no vendor cost and no known price.
	UnpricedEvents int64
	// CostPlanFeesUSD is the part of CostRealUSD that is subscription or seat
	// plan fees (D44).
	CostPlanFeesUSD string
	// UnpricedPlans names plans used in the range whose price is unknown, so
	// their fees are missing from the totals.
	UnpricedPlans []string
}

// Tokens are summed token counts. Reasoning is part of Output.
type Tokens struct {
	Input, Output, CacheRead, CacheWrite, Reasoning int64
}

// effectiveFrom is the effective cost (D6) restricted by a filter ($1 to $9), with the
// joins every report uses: the person (p), their team (t) and, for an
// unassigned pseudo-person, its actor (ua).
const effectiveFrom = `
	FROM cost_daily_effective_between($1::uuid, $2::date, $3::date) e
	LEFT JOIN people p ON p.id = e.person_id
	LEFT JOIN teams t ON t.id = p.team_id
	LEFT JOIN actors ua ON e.person_id IS NULL AND 'actor:' || ua.id::text = e.person_key
	WHERE e.org_id = $1 AND e.day BETWEEN $2::date AND $3::date
	  AND ($4::text[] IS NULL OR e.tool = ANY($4))
	  AND ($5::text[] IS NULL OR p.team_id::text = ANY($5))
	  AND ($6::text[] IS NULL OR e.person_key = ANY($6))
	  AND ($7::text[] IS NULL OR e.repo = ANY($7))
	  AND ($8::text[] IS NULL OR e.model = ANY($8))
	  AND ($9::text[] IS NULL OR e.billing_mode = ANY($9))`

// sessionsIn is the sessions table restricted by a filter: sessions that
// overlap the date range. Billing mode is not known per session, so that
// filter does not apply.
const sessionsIn = `
	FROM sessions s
	JOIN orgs o ON o.id = s.org_id
	JOIN actors a ON a.id = s.actor_id
	LEFT JOIN people p ON p.id = a.person_id
	WHERE s.org_id = $1
	  AND s.last_seen_at >= ($2::date)::timestamp AT TIME ZONE o.reporting_tz
	  AND s.first_seen_at < ($3::date + 1)::timestamp AT TIME ZONE o.reporting_tz
	  AND ($4::text[] IS NULL OR s.tool = ANY($4))
	  AND ($5::text[] IS NULL OR p.team_id::text = ANY($5))
	  AND ($6::text[] IS NULL OR coalesce(a.person_id::text, 'actor:' || a.id::text) = ANY($6))
	  AND ($7::text[] IS NULL OR s.repo = ANY($7))
	  AND ($8::text[] IS NULL OR s.models && $8)`

func (s *Store) filterArgs(f Filter) []any {
	list := func(v []string) any {
		if len(v) == 0 {
			return nil
		}
		return v
	}
	return []any{s.orgID, f.From, f.To, list(f.Tools), list(f.Teams), list(f.People), list(f.Repos), list(f.Models), list(f.BillingModes)}
}

// Summary returns the totals for a filter.
func (s *Store) Summary(ctx context.Context, f Filter) (Totals, error) {
	var t Totals
	args := s.filterArgs(f)
	err := s.db.QueryRow(ctx, `
		SELECT round(coalesce(sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent), 0), 6)::text,
		       round(coalesce(sum(e.cost_usd) FILTER (WHERE e.is_api_equivalent), 0), 6)::text,
		       round(coalesce(sum(e.cost_usd) FILTER (WHERE e.cost_basis = 'plan_fee'), 0), 6)::text,
		       CASE WHEN sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent) > 0 THEN
		         round(coalesce(sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent AND e.cost_basis = 'local_estimated'), 0)
		           / sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent), 4)::float8 END,
		       coalesce(sum(e.input_tokens), 0), coalesce(sum(e.output_tokens), 0),
		       coalesce(sum(e.cache_read_tokens), 0), coalesce(sum(e.cache_write_tokens), 0),
		       coalesce(sum(e.reasoning_tokens), 0),
		       count(DISTINCT e.person_key)`+effectiveFrom, args...).
		Scan(&t.CostRealUSD, &t.CostAPIEquivalentUSD, &t.CostPlanFeesUSD, &t.EstimatedShare,
			&t.Tokens.Input, &t.Tokens.Output, &t.Tokens.CacheRead, &t.Tokens.CacheWrite, &t.Tokens.Reasoning, &t.ActivePeople)
	if err != nil {
		return t, fmt.Errorf("summary: %w", err)
	}
	if err := s.db.QueryRow(ctx, `SELECT count(*)`+sessionsIn, args[:8]...).Scan(&t.Sessions); err != nil {
		return t, fmt.Errorf("summary sessions: %w", err)
	}
	err = s.db.QueryRow(ctx, `
		SELECT coalesce(sum(u.unpriced_event_count), 0)
		FROM usage_daily u
		JOIN actors a ON a.id = u.actor_id
		LEFT JOIN people p ON p.id = a.person_id
		WHERE u.org_id = $1 AND u.day BETWEEN $2::date AND $3::date
		  AND ($4::text[] IS NULL OR u.tool = ANY($4))
		  AND ($5::text[] IS NULL OR p.team_id::text = ANY($5))
		  AND ($6::text[] IS NULL OR coalesce(a.person_id::text, 'actor:' || a.id::text) = ANY($6))
		  AND ($7::text[] IS NULL OR u.repo = ANY($7))
		  AND ($8::text[] IS NULL OR u.model = ANY($8))
		  AND ($9::text[] IS NULL OR u.billing_mode = ANY($9))`, args...).Scan(&t.UnpricedEvents)
	if err != nil {
		return t, fmt.Errorf("summary unpriced: %w", err)
	}
	err = s.db.QueryRow(ctx, `
		SELECT coalesce(array_agg(DISTINCT pu.plan ORDER BY pu.plan), '{}')
		FROM plan_usage pu
		JOIN actors a ON a.id = pu.actor_id
		LEFT JOIN people p ON p.id = a.person_id
		WHERE pu.org_id = $1 AND pu.event_count > 0
		  AND pu.month <= $3::date AND pu.month + interval '1 month' > $2::date
		  AND ($4::text[] IS NULL OR pu.tool = ANY($4))
		  AND ($5::text[] IS NULL OR p.team_id::text = ANY($5))
		  AND ($6::text[] IS NULL OR coalesce(a.person_id::text, 'actor:' || a.id::text) = ANY($6))
		  AND ($7::text[] IS NULL OR pu.billing_mode = ANY($7))
		  AND NOT EXISTS (SELECT 1 FROM plan_prices pp WHERE pp.plan = pu.plan AND pp.effective_from <= pu.month)`,
		args[0], args[1], args[2], args[3], args[4], args[5], args[8]).Scan(&t.UnpricedPlans)
	if err != nil {
		return t, fmt.Errorf("summary unpriced plans: %w", err)
	}
	return t, nil
}

// Dimensions that reports group by.
const (
	DimPerson = "person"
	DimTeam   = "team"
	DimRepo   = "repo"
	DimModel  = "model"
	DimTool   = "tool"
)

// dimension says how to group cost_daily_effective (key, label) and the
// sessions table (sessionKey; with sessionFrom for an extra join).
type dimension struct {
	key, label  string
	sessionKey  string
	sessionFrom string
}

var dimensions = map[string]dimension{
	DimPerson: {
		key:        "e.person_key",
		label:      "coalesce(p.display_name, 'Unassigned ' || ua.kind || ' ' || ua.value)",
		sessionKey: "coalesce(a.person_id::text, 'actor:' || a.id::text)",
	},
	DimTeam: {key: "coalesce(p.team_id::text, '')", label: "coalesce(t.name, '')", sessionKey: "coalesce(p.team_id::text, '')"},
	DimRepo: {key: "e.repo", label: "e.repo", sessionKey: "s.repo"},
	DimModel: {
		key: "e.model", label: "e.model", sessionKey: "m.model",
		sessionFrom: "CROSS JOIN LATERAL unnest(s.models) AS m(model)",
	},
	DimTool: {key: "e.tool", label: "e.tool", sessionKey: "s.tool"},
}

// ValidDimension reports whether reports can group by d.
func ValidDimension(d string) bool { _, ok := dimensions[d]; return ok }

// Row is one group in a breakdown or time series.
type Row struct {
	Period               string // YYYY-MM-DD: the day, or the Monday of the week; "" in a breakdown
	Key                  string // "" means none: no repo, no team, no model
	Label                string
	CostRealUSD          string
	CostAPIEquivalentUSD string
	Tokens               Tokens
	Sessions             int64 // breakdowns only
	// Parts of CostRealUSD by where the cost came from (breakdowns only): our
	// estimate from list prices where no vendor reported a cost, and plan fees.
	// The rest was billed or reported by the vendor.
	CostEstimatedUSD string
	CostPlanFeesUSD  string
}

// ErrBadQuery means a report was asked for an unknown dimension or interval.
var ErrBadQuery = errors.New("bad query")

// Breakdown returns the cost of each group of dimension, largest first (real
// cost, then API-equivalent cost), at most limit rows.
func (s *Store) Breakdown(ctx context.Context, f Filter, dim string, limit int) ([]Row, error) {
	d, ok := dimensions[dim]
	if !ok || limit < 1 {
		return nil, ErrBadQuery
	}
	args := append(s.filterArgs(f), limit)
	rows, err := s.db.Query(ctx, `
		SELECT `+d.key+` AS k, min(`+d.label+`),
		       round(coalesce(sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent), 0), 6)::text,
		       round(coalesce(sum(e.cost_usd) FILTER (WHERE e.is_api_equivalent), 0), 6)::text,
		       sum(e.input_tokens), sum(e.output_tokens), sum(e.cache_read_tokens), sum(e.cache_write_tokens), sum(e.reasoning_tokens),
		       round(coalesce(sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent AND e.cost_basis = 'local_estimated'), 0), 6)::text,
		       round(coalesce(sum(e.cost_usd) FILTER (WHERE e.cost_basis = 'plan_fee'), 0), 6)::text`+
		effectiveFrom+`
		GROUP BY 1
		ORDER BY coalesce(sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent), 0) DESC,
		         coalesce(sum(e.cost_usd) FILTER (WHERE e.is_api_equivalent), 0) DESC, 1
		LIMIT $10`, args...)
	if err != nil {
		return nil, fmt.Errorf("breakdown: %w", err)
	}
	out, err := collectRows(rows, false, true)
	if err != nil {
		return nil, fmt.Errorf("breakdown: %w", err)
	}
	if len(out) == 0 {
		return out, nil
	}

	keys := make([]string, len(out))
	for i, r := range out {
		keys[i] = r.Key
	}
	srows, err := s.db.Query(ctx, `SELECT `+d.sessionKey+`, count(DISTINCT (s.source, s.session_id))`+
		insertFrom(sessionsIn, d.sessionFrom)+` AND `+d.sessionKey+` = ANY($9) GROUP BY 1`,
		append(s.filterArgs(f)[:8], keys)...)
	if err != nil {
		return nil, fmt.Errorf("breakdown sessions: %w", err)
	}
	counts := map[string]int64{}
	var (
		k string
		n int64
	)
	if _, err := pgx.ForEachRow(srows, []any{&k, &n}, func() error { counts[k] = n; return nil }); err != nil {
		return nil, fmt.Errorf("breakdown sessions: %w", err)
	}
	for i := range out {
		out[i].Sessions = counts[out[i].Key]
	}
	return out, nil
}

// insertFrom adds a join right after the FROM clause's last join, before WHERE.
func insertFrom(from, join string) string {
	if join == "" {
		return from
	}
	const where = "\n\tWHERE "
	for i := 0; i+len(where) <= len(from); i++ {
		if from[i:i+len(where)] == where {
			return from[:i] + "\n\t" + join + from[i:]
		}
	}
	return from
}

// Intervals for time series.
const (
	IntervalDay  = "day"
	IntervalWeek = "week"
)

// Timeseries returns cost per period (day, or ISO week starting Monday) and
// group of dimension, or per period alone when dim is "". Periods with no
// usage are left out.
func (s *Store) Timeseries(ctx context.Context, f Filter, dim, interval string) ([]Row, error) {
	key, label := "''", "''"
	if dim != "" {
		d, ok := dimensions[dim]
		if !ok {
			return nil, ErrBadQuery
		}
		key, label = d.key, d.label
	}
	period := "e.day"
	switch interval {
	case IntervalDay:
	case IntervalWeek:
		period = "date_trunc('week', e.day)::date"
	default:
		return nil, ErrBadQuery
	}
	rows, err := s.db.Query(ctx, `
		SELECT `+period+`::text, `+key+` AS k, min(`+label+`),
		       round(coalesce(sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent), 0), 6)::text,
		       round(coalesce(sum(e.cost_usd) FILTER (WHERE e.is_api_equivalent), 0), 6)::text,
		       sum(e.input_tokens), sum(e.output_tokens), sum(e.cache_read_tokens), sum(e.cache_write_tokens), sum(e.reasoning_tokens)`+
		effectiveFrom+`
		GROUP BY 1, 2
		ORDER BY 1, coalesce(sum(e.cost_usd), 0) DESC, 2`, s.filterArgs(f)...)
	if err != nil {
		return nil, fmt.Errorf("timeseries: %w", err)
	}
	out, err := collectRows(rows, true, false)
	if err != nil {
		return nil, fmt.Errorf("timeseries: %w", err)
	}
	return out, nil
}

func collectRows(rows pgx.Rows, withPeriod, withBasis bool) ([]Row, error) {
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Row, error) {
		var row Row
		dest := []any{&row.Key, &row.Label, &row.CostRealUSD, &row.CostAPIEquivalentUSD,
			&row.Tokens.Input, &row.Tokens.Output, &row.Tokens.CacheRead, &row.Tokens.CacheWrite, &row.Tokens.Reasoning}
		if withPeriod {
			dest = append([]any{&row.Period}, dest...)
		}
		if withBasis {
			dest = append(dest, &row.CostEstimatedUSD, &row.CostPlanFeesUSD)
		}
		err := r.Scan(dest...)
		return row, err
	})
}

// Session is one session's metadata, for ranking (D16): its cost is the
// session cost before reconciliation with vendor billing, never a total.
type Session struct {
	Source, SessionID, Tool, Repo string
	PersonKey, Person             string // the person, or the unassigned actor
	Models                        []string
	FirstSeen, LastSeen           time.Time
	Events, Tokens                int64
	CostUSD                       string // 6 decimals
}

// TopSessions returns the most expensive sessions that overlap the filter's
// range, most expensive first. The billing filter does not apply: a session
// has no single billing mode.
func (s *Store) TopSessions(ctx context.Context, f Filter, limit int) ([]Session, error) {
	if limit < 1 {
		return nil, ErrBadQuery
	}
	rows, err := s.db.Query(ctx, `
		SELECT s.source, s.session_id, s.tool, s.repo,
		       coalesce(a.person_id::text, 'actor:' || a.id::text),
		       coalesce(p.display_name, 'Unassigned ' || a.kind || ' ' || a.value),
		       s.models, s.first_seen_at, s.last_seen_at, s.event_count, s.total_tokens, round(s.cost_usd, 6)::text`+
		sessionsIn+`
		ORDER BY s.cost_usd DESC, s.total_tokens DESC, s.source, s.session_id
		LIMIT $9`, append(s.filterArgs(f)[:8], limit)...)
	if err != nil {
		return nil, fmt.Errorf("top sessions: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Session, error) {
		var x Session
		err := r.Scan(&x.Source, &x.SessionID, &x.Tool, &x.Repo, &x.PersonKey, &x.Person, &x.Models,
			&x.FirstSeen, &x.LastSeen, &x.Events, &x.Tokens, &x.CostUSD)
		x.FirstSeen, x.LastSeen = x.FirstSeen.UTC(), x.LastSeen.UTC()
		if x.Models == nil {
			x.Models = []string{}
		}
		return x, err
	})
}
