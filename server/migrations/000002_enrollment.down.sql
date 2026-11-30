ALTER TABLE devices
  DROP COLUMN IF EXISTS collector_version,
  DROP COLUMN IF EXISTS enrollment_code_id;

DROP TABLE IF EXISTS enrollment_codes;
