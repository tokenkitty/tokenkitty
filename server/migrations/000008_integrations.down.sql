ALTER TABLE importer_state
  DROP COLUMN IF EXISTS running_since,
  DROP COLUMN IF EXISTS last_imported,
  DROP COLUMN IF EXISTS last_success_at;
DROP TABLE IF EXISTS integrations;
