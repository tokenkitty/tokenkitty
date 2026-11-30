-- Enrollment codes let a collector register a device. Only a hash of each
-- code is stored; the code itself is shown once, when it is created.
CREATE TABLE enrollment_codes (
  id uuid PRIMARY KEY,
  org_id uuid NOT NULL REFERENCES orgs (id),
  code_hash text NOT NULL UNIQUE,            -- hex SHA-256 of the code
  label text NOT NULL DEFAULT '',            -- e.g. "laptop rollout" or "MDM"
  max_uses int CHECK (max_uses > 0),         -- NULL means unlimited until it expires
  uses int NOT NULL DEFAULT 0 CHECK (uses >= 0),
  expires_at timestamptz NOT NULL,
  created_at timestamptz NOT NULL DEFAULT now(),
  revoked_at timestamptz,
  CHECK (max_uses IS NULL OR uses <= max_uses)
);

ALTER TABLE devices
  ADD COLUMN enrollment_code_id uuid REFERENCES enrollment_codes (id),
  ADD COLUMN collector_version text;
