package store

import (
	"context"
	"fmt"
	"time"
)

// RetentionCutoff is the oldest time a raw usage event may have; the zero
// time when events are kept forever.
func (s *Store) RetentionCutoff() time.Time {
	if s.RawRetention <= 0 {
		return time.Time{}
	}
	return s.now().Add(-s.RawRetention)
}

// DeleteOldEvents deletes raw usage events older than the retention period,
// in batches so ingest is never blocked for long. The daily totals, sessions,
// actors and people are kept: reports and re-attribution keep working (D5,
// D65). It returns how many events it deleted.
func (s *Store) DeleteOldEvents(ctx context.Context) (int64, error) {
	cutoff := s.RetentionCutoff()
	if cutoff.IsZero() {
		return 0, nil
	}
	var total int64
	for {
		tag, err := s.db.Exec(ctx, `DELETE FROM usage_events WHERE event_id IN (
			SELECT event_id FROM usage_events WHERE org_id = $1 AND occurred_at < $2 LIMIT 5000)`, s.orgID, cutoff)
		if err != nil {
			return total, fmt.Errorf("delete old events: %w", err)
		}
		total += tag.RowsAffected()
		if tag.RowsAffected() < 5000 || ctx.Err() != nil {
			return total, ctx.Err()
		}
	}
}
