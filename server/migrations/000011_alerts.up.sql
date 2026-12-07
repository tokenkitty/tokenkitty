-- Alert delivery (M4.1, D57). An alert_events row is claimed once per budget,
-- period and threshold (or once per runaway session) by the unique key; then
-- it is delivered to the channels listed in pending_channels, which shrinks as
-- each channel succeeds. Failed deliveries are retried a few times.
ALTER TABLE alert_events
  ADD COLUMN created_at timestamptz NOT NULL DEFAULT now(),
  ADD COLUMN status text NOT NULL DEFAULT 'pending'
    CHECK (status IN ('pending', 'sent', 'failed', 'no_channels', 'superseded')),
  ADD COLUMN pending_channels jsonb NOT NULL DEFAULT '[]',
  ADD COLUMN attempts int NOT NULL DEFAULT 0,
  ADD COLUMN last_error text NOT NULL DEFAULT '';
CREATE INDEX alert_events_org_created_idx ON alert_events (org_id, created_at DESC);

-- One runaway-session rule per org: a session costing at least max_session_usd,
-- or using at least max_tokens_per_hour, alerts once. NULL turns a limit off.
CREATE TABLE runaway_rules (
  org_id uuid PRIMARY KEY REFERENCES orgs (id),
  max_session_usd numeric(14, 2) CHECK (max_session_usd > 0),
  max_tokens_per_hour bigint CHECK (max_tokens_per_hour > 0),
  channels jsonb NOT NULL DEFAULT '[]',
  updated_at timestamptz NOT NULL DEFAULT now()
);
