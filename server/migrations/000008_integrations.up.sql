-- Vendor API integrations (M3.1, D49). Credentials are a JSON object sealed
-- with AES-256-GCM under a key derived from TOKENKITTY_SECRET_KEY; the API
-- never returns them.
CREATE TABLE integrations (
  org_id uuid NOT NULL REFERENCES orgs (id),
  name text NOT NULL CHECK (name ~ '^[a-z][a-z0-9_]{0,39}$'),
  enabled boolean NOT NULL DEFAULT false,
  credentials bytea,
  updated_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (org_id, name)
);

-- run bookkeeping next to the cursor
ALTER TABLE importer_state
  ADD COLUMN last_success_at timestamptz,
  ADD COLUMN last_imported int NOT NULL DEFAULT 0,
  ADD COLUMN running_since timestamptz;   -- set while a run holds the importer; stale after a crash
