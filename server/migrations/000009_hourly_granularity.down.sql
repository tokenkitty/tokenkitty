DELETE FROM usage_events WHERE granularity = 'hourly';
ALTER TABLE usage_events DROP CONSTRAINT usage_events_granularity_check;
ALTER TABLE usage_events ADD CONSTRAINT usage_events_granularity_check
  CHECK (granularity IN ('turn', 'session', 'daily'));
