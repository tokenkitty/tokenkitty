package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrBadTimeZone means a reporting time zone is not an IANA name.
var ErrBadTimeZone = errors.New("not an IANA time zone")

// TZChange describes a reporting time zone change.
type TZChange struct {
	Changed bool
	// RebuiltFrom is the first day counted fully in the new time zone; nil when
	// there was nothing to rebuild. Earlier days keep their old boundaries.
	RebuiltFrom *time.Time
	DaysRebuilt int64 // usage_daily rows written
}

// SetReportingTZ changes the org's reporting time zone and rebuilds the daily
// rollups from the raw events still kept, in the new time zone (D12, D47).
//
// Raw events older than the retention period are gone, and the oldest kept day
// may be only partly there, so the rebuild starts at the first full day of
// kept events (in the old time zone): rollup rows from that day on are deleted
// and recomputed; earlier rows keep their old day boundaries and their totals.
// Plan months are rebuilt the same way from the first full month.
//
// It holds the ingest lock, so no batch lands during the rebuild.
func (s *Store) SetReportingTZ(ctx context.Context, by, tz string) (TZChange, error) {
	if tz == "" || tz == "Local" {
		return TZChange{}, ErrBadTimeZone
	}
	if _, err := time.LoadLocation(tz); err != nil {
		return TZChange{}, ErrBadTimeZone
	}
	var out TZChange
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('tokenkitty:ingest:' || $1))`, s.orgID); err != nil {
			return err
		}
		var old string
		if err := tx.QueryRow(ctx, `SELECT reporting_tz FROM orgs WHERE id = $1 FOR UPDATE`, s.orgID).Scan(&old); err != nil {
			return err
		}
		if old == tz {
			return nil
		}
		out.Changed = true

		// B: midnight (old zone) of the first full day of kept raw events
		var cut *time.Time
		if err := tx.QueryRow(ctx, `
			SELECT ((min(occurred_at) AT TIME ZONE $2)::date + 1)::timestamp AT TIME ZONE $2
			FROM usage_events WHERE org_id = $1`, s.orgID, old).Scan(&cut); err != nil {
			return fmt.Errorf("find rebuild start: %w", err)
		}
		if _, err := tx.Exec(ctx, `UPDATE orgs SET reporting_tz = $2 WHERE id = $1`, s.orgID, tz); err != nil {
			return err
		}
		if cut == nil {
			// no raw events: nothing to rebuild, and every day is on the new boundaries
			if _, err := tx.Exec(ctx, `UPDATE orgs SET rollup_rebuilt_from = NULL WHERE id = $1`, s.orgID); err != nil {
				return err
			}
			return audit(ctx, tx, by, "org.reporting_tz", map[string]any{"from": old, "to": tz})
		}

		// daily rollups: days (old zone) from B on are complete in the raw events
		if _, err := tx.Exec(ctx, `DELETE FROM usage_daily WHERE org_id = $1 AND day >= ($2::timestamptz AT TIME ZONE $3)::date`,
			s.orgID, *cut, old); err != nil {
			return fmt.Errorf("clear daily rollups: %w", err)
		}
		tag, err := tx.Exec(ctx, `
			INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode,
				input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, reasoning_tokens,
				requests, event_count, cost_reported_usd, cost_estimated_usd, estimated_event_count, unpriced_event_count)
			SELECT e.org_id, (e.occurred_at AT TIME ZONE $3)::date, e.source, e.tool, e.origin, e.actor_id, e.repo, e.model, e.billing_mode,
				sum(e.input_tokens), sum(e.output_tokens), sum(e.cache_read_tokens), sum(e.cache_write_tokens),
				sum(e.cache_write_1h_tokens), sum(e.reasoning_tokens), sum(e.requests), count(*),
				coalesce(sum(e.cost_reported_usd), 0),
				coalesce(sum(e.cost_estimated_usd) FILTER (WHERE e.cost_reported_usd IS NULL), 0),
				count(*) FILTER (WHERE e.cost_reported_usd IS NULL AND e.cost_estimated_usd IS NOT NULL),
				count(*) FILTER (WHERE e.cost_reported_usd IS NULL AND e.cost_estimated_usd IS NULL)
			FROM usage_events e
			WHERE e.org_id = $1 AND e.occurred_at >= $2
			GROUP BY 1, 2, 3, 4, 5, 6, 7, 8, 9
			ON CONFLICT (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode) DO UPDATE SET
				input_tokens = usage_daily.input_tokens + EXCLUDED.input_tokens,
				output_tokens = usage_daily.output_tokens + EXCLUDED.output_tokens,
				cache_read_tokens = usage_daily.cache_read_tokens + EXCLUDED.cache_read_tokens,
				cache_write_tokens = usage_daily.cache_write_tokens + EXCLUDED.cache_write_tokens,
				cache_write_1h_tokens = usage_daily.cache_write_1h_tokens + EXCLUDED.cache_write_1h_tokens,
				reasoning_tokens = usage_daily.reasoning_tokens + EXCLUDED.reasoning_tokens,
				requests = usage_daily.requests + EXCLUDED.requests,
				event_count = usage_daily.event_count + EXCLUDED.event_count,
				cost_reported_usd = usage_daily.cost_reported_usd + EXCLUDED.cost_reported_usd,
				cost_estimated_usd = usage_daily.cost_estimated_usd + EXCLUDED.cost_estimated_usd,
				estimated_event_count = usage_daily.estimated_event_count + EXCLUDED.estimated_event_count,
				unpriced_event_count = usage_daily.unpriced_event_count + EXCLUDED.unpriced_event_count`,
			s.orgID, *cut, tz)
		if err != nil {
			return fmt.Errorf("rebuild daily rollups: %w", err)
		}
		out.DaysRebuilt = tag.RowsAffected()

		// plan months: months (old zone) starting at or after B
		var monthCut time.Time
		if err := tx.QueryRow(ctx, `
			SELECT (CASE WHEN extract(day from d) = 1 THEN d ELSE (date_trunc('month', d) + interval '1 month')::date END)::timestamp AT TIME ZONE $2
			FROM (SELECT ($1::timestamptz AT TIME ZONE $2)::date AS d) x`, *cut, old).Scan(&monthCut); err != nil {
			return fmt.Errorf("find plan month start: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM plan_usage WHERE org_id = $1 AND month >= ($2::timestamptz AT TIME ZONE $3)::date`,
			s.orgID, monthCut, old); err != nil {
			return fmt.Errorf("clear plan months: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO plan_usage (org_id, month, actor_id, tool, plan, billing_mode, event_count)
			SELECT e.org_id, date_trunc('month', e.occurred_at AT TIME ZONE $3)::date, e.actor_id, e.tool, e.plan, e.billing_mode, count(*)
			FROM usage_events e
			WHERE e.org_id = $1 AND e.occurred_at >= $2 AND e.plan <> '' AND e.billing_mode IN ('subscription', 'seat')
			GROUP BY 1, 2, 3, 4, 5, 6
			ON CONFLICT (org_id, month, actor_id, tool, plan, billing_mode) DO UPDATE SET
				event_count = plan_usage.event_count + EXCLUDED.event_count`, s.orgID, monthCut, tz); err != nil {
			return fmt.Errorf("rebuild plan months: %w", err)
		}

		// the first day (new zone) that starts at or after B is fully on the new boundaries
		var from time.Time
		if err := tx.QueryRow(ctx, `
			SELECT CASE WHEN ((d::timestamp AT TIME ZONE $2) >= $1) THEN d ELSE d + 1 END
			FROM (SELECT ($1::timestamptz AT TIME ZONE $2)::date AS d) x`, *cut, tz).Scan(&from); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE orgs SET rollup_rebuilt_from = $2 WHERE id = $1`, s.orgID, from); err != nil {
			return err
		}
		out.RebuiltFrom = &from
		return audit(ctx, tx, by, "org.reporting_tz", map[string]any{"from": old, "to": tz, "rebuilt_from": from.Format(time.DateOnly), "rows": out.DaysRebuilt})
	})
	return out, err
}
