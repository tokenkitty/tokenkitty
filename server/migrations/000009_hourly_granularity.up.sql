-- Vendor usage in hourly buckets (D50), so hours land on the right day in
-- any reporting time zone.
ALTER TABLE usage_events DROP CONSTRAINT usage_events_granularity_check;
ALTER TABLE usage_events ADD CONSTRAINT usage_events_granularity_check
  CHECK (granularity IN ('turn', 'session', 'daily', 'hourly'));
