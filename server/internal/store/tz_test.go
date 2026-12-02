package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// TestSetReportingTZ is the M3.5 acceptance path for a time zone change:
// days still covered by raw events match a full recomputation in the new
// zone, older days keep their old boundaries, and no event or dollar is lost
// or counted twice.
func TestSetReportingTZ(t *testing.T) {
	for _, tz := range []string{"Asia/Tokyo", "America/Los_Angeles"} { // ahead of and behind UTC
		t.Run(tz, func(t *testing.T) {
			s, dev, _ := ingestStore(t, "UTC")
			ctx := context.Background()

			// events every 7 hours for 10 days from 2026-06-01, some on a plan
			var events []event.UsageEvent
			start := time.Date(2026, 6, 1, 1, 0, 0, 0, time.UTC)
			for i := range 34 {
				at := start.Add(time.Duration(i) * 7 * time.Hour)
				e := usage(fmt.Sprintf("m%02d", i), "s", at, "claude-sonnet-5", event.Tokens{Input: 10, Output: int64(100 + i)})
				if i%2 == 0 {
					e.BillingMode, e.Plan = event.BillingSubscription, "claude_pro"
				}
				events = append(events, e)
			}
			if _, err := s.Ingest(ctx, dev, events); err != nil {
				t.Fatal(err)
			}

			// retention has removed raw events before 2026-06-03 06:00 UTC: June 1-2 only exist in the
			// rollups, and June 3 only partly in raw events
			if _, err := s.db.Exec(ctx, `DELETE FROM usage_events WHERE occurred_at < '2026-06-03T06:00:00Z'`); err != nil {
				t.Fatal(err)
			}
			type totals struct {
				events, output int64
				cost           string
			}
			total := func() totals {
				t.Helper()
				var v totals
				if err := s.db.QueryRow(ctx, `SELECT sum(event_count), sum(output_tokens), sum(cost_reported_usd + cost_estimated_usd)::text FROM usage_daily`).
					Scan(&v.events, &v.output, &v.cost); err != nil {
					t.Fatal(err)
				}
				return v
			}
			before := total()
			var june1 int64
			if err := s.db.QueryRow(ctx, `SELECT sum(event_count) FROM usage_daily WHERE day = '2026-06-01'`).Scan(&june1); err != nil {
				t.Fatal(err)
			}
			var plansBefore int64
			if err := s.db.QueryRow(ctx, `SELECT sum(event_count) FROM plan_usage`).Scan(&plansBefore); err != nil {
				t.Fatal(err)
			}

			res, err := s.SetReportingTZ(ctx, "", tz)
			if err != nil {
				t.Fatal(err)
			}
			// the first full kept day in UTC is June 4; the first day fully in the new zone starts at or after it
			want := "2026-06-04" // June 4 00:00 in Los Angeles is after June 4 00:00 UTC
			if tz == "Asia/Tokyo" {
				want = "2026-06-05" // June 4 00:00 in Tokyo is before June 4 00:00 UTC
			}
			if !res.Changed || res.RebuiltFrom == nil || res.RebuiltFrom.Format(time.DateOnly) != want {
				t.Fatalf("result %+v, want rebuilt from %s", res, want)
			}
			info, err := s.OrgInfo(ctx)
			if err != nil || info.ReportingTZ != tz || info.RollupRebuiltFrom == nil || info.RollupRebuiltFrom.Format(time.DateOnly) != want {
				t.Fatalf("org %+v %v", info, err)
			}

			if after := total(); after != before {
				t.Errorf("totals changed: %+v -> %+v", before, after)
			}
			var june1After int64
			if err := s.db.QueryRow(ctx, `SELECT sum(event_count) FROM usage_daily WHERE day = '2026-06-01'`).Scan(&june1After); err != nil || june1After != june1 {
				t.Errorf("June 1 (no raw events left) changed: %d -> %d, %v", june1, june1After, err)
			}
			var plansAfter int64
			if err := s.db.QueryRow(ctx, `SELECT sum(event_count) FROM plan_usage`).Scan(&plansAfter); err != nil || plansAfter != plansBefore {
				t.Errorf("plan months changed: %d -> %d, %v", plansBefore, plansAfter, err)
			}

			// every day from the rebuild on matches a recomputation from raw events in the new zone
			var diff int
			if err := s.db.QueryRow(ctx, `
				WITH r AS (
					SELECT (occurred_at AT TIME ZONE $1)::date AS day, count(*) AS n, sum(output_tokens) AS out
					FROM usage_events GROUP BY 1),
				d AS (SELECT day, sum(event_count) AS n, sum(output_tokens) AS out FROM usage_daily GROUP BY 1)
				SELECT count(*) FROM r FULL JOIN d USING (day)
				WHERE day >= $2::date AND (r.n IS DISTINCT FROM d.n OR r.out IS DISTINCT FROM d.out)`, tz, want).Scan(&diff); err != nil {
				t.Fatal(err)
			}
			if diff != 0 {
				t.Errorf("%d rebuilt days differ from a recomputation", diff)
			}

			// new events use the new zone
			late := usage("late", "s", time.Date(2026, 6, 20, 23, 30, 0, 0, time.UTC), "claude-sonnet-5", event.Tokens{Output: 1})
			if _, err := s.Ingest(ctx, dev, []event.UsageEvent{late}); err != nil {
				t.Fatal(err)
			}
			loc, _ := time.LoadLocation(tz)
			var n int
			if err := s.db.QueryRow(ctx, `SELECT count(*) FROM usage_daily WHERE day = $1::date AND output_tokens = 1`,
				late.OccurredAt.In(loc).Format(time.DateOnly)).Scan(&n); err != nil || n != 1 {
				t.Errorf("late event not on its new-zone day: %d %v", n, err)
			}
		})
	}
}

func TestSetReportingTZEdges(t *testing.T) {
	s, _, _ := ingestStore(t, "UTC")
	ctx := context.Background()

	for _, bad := range []string{"", "Local", "Mars/Olympus", "utc+3"} {
		if _, err := s.SetReportingTZ(ctx, "", bad); !errors.Is(err, ErrBadTimeZone) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if res, err := s.SetReportingTZ(ctx, "", "UTC"); err != nil || res.Changed {
		t.Errorf("same zone: %+v %v", res, err)
	}
	// no events yet: the zone changes, nothing is rebuilt and no day is flagged
	res, err := s.SetReportingTZ(ctx, "", "Europe/Berlin")
	if err != nil || !res.Changed || res.RebuiltFrom != nil {
		t.Fatalf("empty org: %+v %v", res, err)
	}
	if info, _ := s.OrgInfo(ctx); info.ReportingTZ != "Europe/Berlin" || info.RollupRebuiltFrom != nil {
		t.Errorf("org %+v", info)
	}
	var audits int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM audit_log WHERE action = 'org.reporting_tz'`).Scan(&audits); err != nil || audits != 1 {
		t.Errorf("audit entries %d %v", audits, err)
	}
}
