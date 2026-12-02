package store

import (
	"context"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/pricing"
)

// ingestStore returns a store whose org reports in tz, and two enrolled devices.
func ingestStore(t *testing.T, tz string) (*Store, Device, Device) {
	t.Helper()
	db, _ := testDB(t)
	ctx := context.Background()
	org, _, err := EnsureOrg(ctx, db, "Acme", tz)
	if err != nil {
		t.Fatal(err)
	}
	s := New(db, org.ID, pricing.Default())
	if _, err := s.CreateEnrollCode(ctx, "code", "", 0, time.Hour); err != nil {
		t.Fatal(err)
	}
	var devs []Device
	for i, email := range []string{"a@example.com", "b@example.com"} {
		tok := fmt.Sprintf("token-%d", i)
		if _, err := s.Enroll(ctx, EnrollInput{CodeHash: "code", Email: email, TokenHash: tok}); err != nil {
			t.Fatal(err)
		}
		d, err := s.DeviceByTokenHash(ctx, tok)
		if err != nil {
			t.Fatal(err)
		}
		devs = append(devs, d)
	}
	return s, devs[0], devs[1]
}

func usage(msg, session string, at time.Time, model string, tok event.Tokens) event.UsageEvent {
	return event.UsageEvent{
		EventID:          event.LocalID(event.SourceClaudeCodeLocal, msg, "req-"+msg),
		Source:           event.SourceClaudeCodeLocal,
		Tool:             event.ToolClaudeCode,
		Origin:           event.OriginLocal,
		Granularity:      event.GranularityTurn,
		OccurredAt:       at.UTC(),
		SessionID:        session,
		Repo:             "github.com/acme/api",
		Model:            model,
		Provider:         event.ProviderAnthropic,
		Tokens:           tok,
		Requests:         1,
		BillingMode:      event.BillingUnknown,
		CollectorVersion: "0.0.0-test",
	}
}

// checkRollups fails the test if usage_daily or sessions disagree with a full
// recomputation from usage_events.
func checkRollups(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	var planDiff int
	if err := s.db.QueryRow(ctx, `
		WITH r AS (
			SELECT e.org_id, date_trunc('month', e.occurred_at AT TIME ZONE o.reporting_tz)::date AS month, e.actor_id,
				e.tool, e.plan, e.billing_mode, count(*) AS n
			FROM usage_events e JOIN orgs o ON o.id = e.org_id
			WHERE e.plan <> '' AND e.billing_mode IN ('subscription', 'seat')
			GROUP BY 1, 2, 3, 4, 5, 6)
		SELECT count(*) FROM r FULL JOIN plan_usage p USING (org_id, month, actor_id, tool, plan, billing_mode)
		WHERE r.n IS DISTINCT FROM p.event_count`).Scan(&planDiff); err != nil {
		t.Fatal(err)
	}
	if planDiff != 0 {
		t.Errorf("plan_usage differs from a recomputation in %d rows", planDiff)
	}
	var dailyDiff int
	err := s.db.QueryRow(ctx, `
		WITH recomputed AS (
			SELECT e.org_id, (e.occurred_at AT TIME ZONE o.reporting_tz)::date AS day, e.source, e.tool, e.origin,
				e.actor_id, e.repo, e.model, e.billing_mode,
				sum(e.input_tokens) AS input_tokens, sum(e.output_tokens) AS output_tokens,
				sum(e.cache_read_tokens) AS cache_read_tokens, sum(e.cache_write_tokens) AS cache_write_tokens,
				sum(e.cache_write_1h_tokens) AS cache_write_1h_tokens, sum(e.reasoning_tokens) AS reasoning_tokens,
				sum(e.requests) AS requests, count(*) AS event_count,
				coalesce(sum(e.cost_reported_usd), 0)::numeric(14,6) AS cost_reported_usd,
				coalesce(sum(e.cost_estimated_usd) FILTER (WHERE e.cost_reported_usd IS NULL), 0)::numeric(14,6) AS cost_estimated_usd,
				count(*) FILTER (WHERE e.cost_reported_usd IS NULL AND e.cost_estimated_usd IS NOT NULL) AS estimated_event_count,
				count(*) FILTER (WHERE e.cost_reported_usd IS NULL AND e.cost_estimated_usd IS NULL) AS unpriced_event_count
			FROM usage_events e JOIN orgs o ON o.id = e.org_id
			GROUP BY 1, 2, 3, 4, 5, 6, 7, 8, 9),
		stored AS (
			SELECT org_id, day, source, tool, origin, actor_id, repo, model, billing_mode,
				input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, reasoning_tokens,
				requests, event_count, cost_reported_usd::numeric(14,6), cost_estimated_usd::numeric(14,6),
				estimated_event_count, unpriced_event_count
			FROM usage_daily)
		SELECT count(*) FROM ((SELECT * FROM recomputed EXCEPT SELECT * FROM stored)
			UNION ALL (SELECT * FROM stored EXCEPT SELECT * FROM recomputed)) d`).Scan(&dailyDiff)
	if err != nil {
		t.Fatal(err)
	}
	if dailyDiff != 0 {
		t.Errorf("usage_daily differs from a recomputation in %d rows", dailyDiff)
	}

	// sessions: counts, tokens and cost are exact; first/last seen and models may
	// keep values from a copy that moved to its original session, so they only
	// have to cover the recomputed range
	var sessionDiff int
	err = s.db.QueryRow(ctx, `
		WITH r AS (
			SELECT org_id, source, session_id, count(*) AS n,
				sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens) AS tokens,
				sum(coalesce(cost_reported_usd, cost_estimated_usd, 0)) AS cost,
				min(occurred_at) AS first, max(occurred_at) AS last,
				coalesce(array_agg(DISTINCT model) FILTER (WHERE model <> ''), '{}') AS models
			FROM usage_events WHERE session_id IS NOT NULL GROUP BY 1, 2, 3)
		SELECT count(*) FROM r FULL JOIN sessions s USING (org_id, source, session_id)
		WHERE r.n IS DISTINCT FROM s.event_count OR r.tokens IS DISTINCT FROM s.total_tokens
			OR r.cost IS DISTINCT FROM s.cost_usd OR NOT coalesce(s.first_seen_at <= r.first, false)
			OR NOT coalesce(s.last_seen_at >= r.last, false) OR NOT coalesce(s.models @> r.models, false)`).Scan(&sessionDiff)
	if err != nil {
		t.Fatal(err)
	}
	if sessionDiff != 0 {
		t.Errorf("sessions differ from a recomputation in %d rows", sessionDiff)
		rows, err := s.db.Query(ctx, `
			WITH r AS (
				SELECT org_id, source, session_id, count(*) AS n,
					sum(input_tokens + output_tokens + cache_read_tokens + cache_write_tokens) AS tokens,
					sum(coalesce(cost_reported_usd, cost_estimated_usd, 0)) AS cost, min(occurred_at) AS first, max(occurred_at) AS last
				FROM usage_events WHERE session_id IS NOT NULL GROUP BY 1, 2, 3)
			SELECT coalesce(r.session_id, s.session_id), format('recomputed n=%s tokens=%s cost=%s first=%s last=%s | stored n=%s tokens=%s cost=%s first=%s last=%s',
				r.n, r.tokens, r.cost, r.first, r.last, s.event_count, s.total_tokens, s.cost_usd, s.first_seen_at, s.last_seen_at)
			FROM r FULL JOIN sessions s USING (org_id, source, session_id)
			WHERE r.n IS DISTINCT FROM s.event_count OR r.tokens IS DISTINCT FROM s.total_tokens OR r.cost IS DISTINCT FROM s.cost_usd
				OR NOT coalesce(s.first_seen_at <= r.first, false) OR NOT coalesce(s.last_seen_at >= r.last, false)`)
		if err == nil {
			for rows.Next() {
				var id, detail string
				_ = rows.Scan(&id, &detail)
				t.Logf("session %s: %s", id, detail)
			}
		}
	}
}

func TestIngestDuplicates(t *testing.T) {
	s, dev, _ := ingestStore(t, "UTC")
	ctx := context.Background()
	at := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	batch := []event.UsageEvent{
		usage("m1", "s1", at, "claude-opus-5-5", event.Tokens{Input: 3, Output: 150, CacheWrite: 2000, CacheWrite1h: 2000}),
		usage("m2", "s1", at.Add(time.Minute), "claude-sonnet-5", event.Tokens{Input: 5, Output: 80}),
	}

	res, err := s.Ingest(ctx, dev, batch)
	if err != nil || res != (IngestResult{Accepted: 2}) {
		t.Fatalf("first: %+v %v", res, err)
	}
	res, err = s.Ingest(ctx, dev, batch)
	if err != nil || res != (IngestResult{Duplicates: 2}) {
		t.Fatalf("resend: %+v %v", res, err)
	}
	var events, rollupEvents, output int64
	if err := s.db.QueryRow(ctx, `SELECT (SELECT count(*) FROM usage_events), (SELECT sum(event_count) FROM usage_daily),
		(SELECT sum(output_tokens) FROM usage_daily)`).Scan(&events, &rollupEvents, &output); err != nil {
		t.Fatal(err)
	}
	if events != 2 || rollupEvents != 2 || output != 230 {
		t.Errorf("after resend: %d events, %d in rollup, %d output", events, rollupEvents, output)
	}
	checkRollups(t, s)
}

func TestIngestReportingTimeZone(t *testing.T) {
	s, dev, _ := ingestStore(t, "Africa/Addis_Ababa") // UTC+3
	ctx := context.Background()
	if _, err := s.Ingest(ctx, dev, []event.UsageEvent{
		usage("late", "s1", time.Date(2026, 11, 26, 23, 30, 0, 0, time.UTC), "claude-opus-5-5", event.Tokens{Output: 10}),
		usage("early", "s1", time.Date(2026, 11, 26, 20, 30, 0, 0, time.UTC), "claude-opus-5-5", event.Tokens{Output: 10}),
	}); err != nil {
		t.Fatal(err)
	}
	rows, err := s.db.Query(ctx, `SELECT day::text, event_count FROM usage_daily ORDER BY day`)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for rows.Next() {
		var day string
		var n int
		if err := rows.Scan(&day, &n); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%s:%d", day, n))
	}
	// 23:30 UTC is 02:30 the next day in Addis Ababa; 20:30 UTC is 23:30 the same day
	if fmt.Sprint(got) != "[2026-11-26:1 2026-11-27:1]" {
		t.Errorf("days = %v", got)
	}
	checkRollups(t, s)
}

func TestIngestCosts(t *testing.T) {
	s, dev, _ := ingestStore(t, "UTC")
	ctx := context.Background()
	at := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	reported := event.Money(1_250_000)
	withVendorCost := usage("vendor", "s1", at, "claude-opus-5-5", event.Tokens{Output: 1000})
	withVendorCost.CostReportedUSD = &reported
	if _, err := s.Ingest(ctx, dev, []event.UsageEvent{
		withVendorCost, // reported $1.25 (our estimate $0.02 is kept on the event but not rolled up)
		usage("priced", "s1", at, "claude-opus-5-5", event.Tokens{Output: 1000}), // estimated $0.02
		usage("unpriced", "s1", at, "mystery-model", event.Tokens{Output: 1000}), // no price
	}); err != nil {
		t.Fatal(err)
	}
	var rep, est string
	var estN, unN int
	if err := s.db.QueryRow(ctx, `SELECT sum(cost_reported_usd)::text, sum(cost_estimated_usd)::text,
		sum(estimated_event_count), sum(unpriced_event_count) FROM usage_daily`).Scan(&rep, &est, &estN, &unN); err != nil {
		t.Fatal(err)
	}
	if rep != "1.250000" || est != "0.020000" || estN != 1 || unN != 1 {
		t.Errorf("reported %s estimated %s (%d estimated, %d unpriced)", rep, est, estN, unN)
	}
	var vendorEstimate *string
	if err := s.db.QueryRow(ctx, `SELECT cost_estimated_usd::text FROM usage_events WHERE event_id = $1`,
		withVendorCost.EventID).Scan(&vendorEstimate); err != nil || vendorEstimate == nil || *vendorEstimate != "0.020000" {
		t.Errorf("estimate stored next to the reported cost = %v, %v", vendorEstimate, err)
	}
	var sessionCost string
	if err := s.db.QueryRow(ctx, `SELECT cost_usd::text FROM sessions`).Scan(&sessionCost); err != nil || sessionCost != "1.270000" {
		t.Errorf("session cost (reported else estimated) = %s, %v", sessionCost, err)
	}
	checkRollups(t, s)
}

func TestIngestMergesCopies(t *testing.T) {
	s, dev, other := ingestStore(t, "UTC")
	ctx := context.Background()
	at := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	partial := usage("m", "orig", at, "claude-opus-5-5", event.Tokens{Output: 12})
	final := usage("m", "orig", at.Add(time.Second), "claude-opus-5-5", event.Tokens{Output: 150})
	fork := usage("m", "fork", at.Add(time.Hour), "claude-opus-5-5", event.Tokens{Output: 150})

	ingest := func(d Device, e event.UsageEvent) IngestResult {
		t.Helper()
		res, err := s.Ingest(ctx, d, []event.UsageEvent{e})
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	// the fork copy arrives first, from another device
	if r := ingest(other, fork); r.Accepted != 1 {
		t.Fatalf("fork: %+v", r)
	}
	if r := ingest(dev, partial); r.Accepted != 1 {
		t.Fatalf("partial: %+v", r)
	}
	// the final copy has the same counts as the merged row (the fork's), so nothing changes
	if r := ingest(dev, final); r.Duplicates != 1 {
		t.Fatalf("final: %+v", r)
	}
	if r := ingest(other, fork); r.Duplicates != 1 {
		t.Fatalf("fork again: %+v", r)
	}

	var at2 time.Time
	var session, device string
	var output int64
	if err := s.db.QueryRow(ctx, `SELECT occurred_at, session_id, device_id::text, output_tokens FROM usage_events`).
		Scan(&at2, &session, &device, &output); err != nil {
		t.Fatal(err)
	}
	if !at2.Equal(at) || session != "orig" || device != dev.ID || output != 150 {
		t.Errorf("merged event: %v %s %s %d", at2, session, device, output)
	}
	var sessions int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 1 {
		t.Errorf("sessions = %d (the emptied fork session should be removed), %v", sessions, err)
	}
	checkRollups(t, s)
}

// TestIngestKeepsTheKnownPlan: a re-scan that knows the plan upgrades a stored
// event, and a later copy that does not know it never removes it.
func TestIngestKeepsTheKnownPlan(t *testing.T) {
	s, dev, _ := ingestStore(t, "UTC")
	ctx := context.Background()
	at := time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC)
	unknown := usage("m", "s", at, "claude-sonnet-5", event.Tokens{Input: 10, Output: 100})
	pro := unknown
	pro.BillingMode, pro.Plan = event.BillingSubscription, "claude_pro"

	stored := func() (string, string) {
		t.Helper()
		var mode, plan string
		if err := s.db.QueryRow(ctx, `SELECT billing_mode, plan FROM usage_events`).Scan(&mode, &plan); err != nil {
			t.Fatal(err)
		}
		return mode, plan
	}
	steps := []struct {
		name     string
		send     event.UsageEvent
		accepted int
		mode     string
		plan     string
	}{
		{"first copy, plan unknown", unknown, 1, "unknown", ""},
		{"re-scan that knows the plan", pro, 1, "subscription", "claude_pro"},
		{"older collector re-sends without it", unknown, 0, "subscription", "claude_pro"},
		{"same copy again", pro, 0, "subscription", "claude_pro"},
	}
	for _, st := range steps {
		res, err := s.Ingest(ctx, dev, []event.UsageEvent{st.send})
		if err != nil {
			t.Fatal(err)
		}
		if res.Accepted != st.accepted {
			t.Errorf("%s: %+v, want %d accepted", st.name, res, st.accepted)
		}
		if mode, plan := stored(); mode != st.mode || plan != st.plan {
			t.Errorf("%s: stored %s/%q, want %s/%q", st.name, mode, plan, st.mode, st.plan)
		}
	}
	checkRollups(t, s)
}

func TestIngestSessionAcrossBatchesAndDays(t *testing.T) {
	s, dev, _ := ingestStore(t, "UTC")
	ctx := context.Background()
	day1 := time.Date(2026, 11, 27, 23, 50, 0, 0, time.UTC)
	for i, at := range []time.Time{day1, day1.Add(20 * time.Minute), day1.Add(26 * time.Hour)} {
		e := usage(fmt.Sprintf("m%d", i), "long", at, "claude-opus-5-5", event.Tokens{Input: 1, Output: 10})
		if _, err := s.Ingest(ctx, dev, []event.UsageEvent{e}); err != nil {
			t.Fatal(err)
		}
	}
	var n, tokens int64
	var first, last time.Time
	if err := s.db.QueryRow(ctx, `SELECT event_count, total_tokens, first_seen_at, last_seen_at FROM sessions WHERE session_id = 'long'`).
		Scan(&n, &tokens, &first, &last); err != nil {
		t.Fatal(err)
	}
	if n != 3 || tokens != 33 || !first.Equal(day1) || !last.Equal(day1.Add(26*time.Hour)) {
		t.Errorf("session: %d events, %d tokens, %v to %v", n, tokens, first, last)
	}
	var days int
	if err := s.db.QueryRow(ctx, `SELECT count(DISTINCT day) FROM usage_daily`).Scan(&days); err != nil || days != 3 {
		t.Errorf("days = %d, %v", days, err)
	}
	checkRollups(t, s)
}

// TestIngestRollupsMatchRecomputation sends random batches full of duplicates,
// streaming partials, forked copies and two devices, and checks after every
// batch that the rollups equal a recomputation from the raw events.
//
// TOKENKITTY_INGEST_SEEDS raises the number of random seeds (default 4) for a longer local run.
func TestIngestRollupsMatchRecomputation(t *testing.T) {
	seeds := uint64(4)
	if n, err := strconv.ParseUint(os.Getenv("TOKENKITTY_INGEST_SEEDS"), 10, 32); err == nil && n > 0 {
		seeds = n
	}
	for seed := uint64(1); seed <= seeds; seed++ {
		t.Run(fmt.Sprintf("seed %d", seed), func(t *testing.T) {
			s, devA, devB := ingestStore(t, "America/New_York")
			ctx := context.Background()
			rng := rand.New(rand.NewPCG(seed, 99))
			start := time.Date(2026, 11, 27, 3, 0, 0, 0, time.UTC) // near midnight in New York

			type message struct {
				ev event.UsageEvent
			}
			models := []string{"claude-opus-5-5", "claude-sonnet-5", "claude-haiku-5-5", "mystery-model"}
			var msgs []message
			for i := range 50 {
				cw := rng.Int64N(5000)
				tok := event.Tokens{Input: rng.Int64N(50), Output: 1 + rng.Int64N(800), CacheRead: rng.Int64N(200_000), CacheWrite: cw, CacheWrite1h: rng.Int64N(cw + 1)}
				tok.Reasoning = rng.Int64N(tok.Output + 1)
				e := usage(fmt.Sprintf("s%d-m%d", seed, i), fmt.Sprintf("sess-%d", rng.IntN(6)),
					start.Add(time.Duration(rng.IntN(72*60))*time.Minute), models[rng.IntN(len(models))], tok)
				if rng.IntN(10) == 0 {
					c := event.Money(rng.Int64N(3_000_000))
					e.CostReportedUSD = &c
				}
				if rng.IntN(3) == 0 {
					e.Repo = "github.com/acme/web"
				}
				if rng.IntN(4) == 0 {
					e.SessionID = ""
				}
				msgs = append(msgs, message{ev: e})
			}

			for b := range 10 {
				var batch []event.UsageEvent
				for range 20 {
					m := msgs[rng.IntN(len(msgs))].ev
					switch rng.IntN(4) {
					case 0: // a streaming partial: fewer output tokens
						m.Tokens.Output = m.Tokens.Output / 2
						m.Tokens.Reasoning = min(m.Tokens.Reasoning, m.Tokens.Output)
					case 1: // a forked copy: later, in another session
						m.OccurredAt = m.OccurredAt.Add(time.Duration(1+rng.IntN(48)) * time.Hour)
						if m.SessionID != "" {
							m.SessionID = "fork-" + m.SessionID
						}
					}
					batch = append(batch, m)
				}
				dev := devA
				if b%3 == 2 {
					dev = devB
				}
				if _, err := s.Ingest(ctx, dev, batch); err != nil {
					t.Fatal(err)
				}
				checkRollups(t, s)
				if t.Failed() {
					t.Fatalf("rollups diverged after batch %d", b)
				}
			}
		})
	}
}
