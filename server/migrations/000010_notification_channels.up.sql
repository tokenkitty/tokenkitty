-- Where alerts go (M4.1, D56): Slack incoming webhooks, generic webhooks and
-- email. The target (URL, signing secret, recipients) is a JSON object sealed
-- with TOKENKITTY_SECRET_KEY, like integration credentials; only a masked hint
-- is kept in the clear for lists.
CREATE TABLE notification_channels (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL REFERENCES orgs (id),
  kind text NOT NULL CHECK (kind IN ('slack', 'webhook', 'email')),
  name text NOT NULL CHECK (length(name) BETWEEN 1 AND 100),
  config bytea NOT NULL,
  hint text NOT NULL DEFAULT '',
  created_at timestamptz NOT NULL DEFAULT now(),
  updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notification_channels_org_idx ON notification_channels (org_id);
