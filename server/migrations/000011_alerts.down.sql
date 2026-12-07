DROP TABLE IF EXISTS runaway_rules;
DROP INDEX IF EXISTS alert_events_org_created_idx;
ALTER TABLE alert_events
  DROP COLUMN IF EXISTS last_error,
  DROP COLUMN IF EXISTS attempts,
  DROP COLUMN IF EXISTS pending_channels,
  DROP COLUMN IF EXISTS status,
  DROP COLUMN IF EXISTS created_at;
