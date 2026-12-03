package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Integration is a configured vendor API importer and its last run.
type Integration struct {
	Name        string
	Enabled     bool
	Credentials []byte // sealed; nil when none are stored
	UpdatedAt   time.Time
	Run         ImporterRun
}

// ImporterRun is an importer's cursor and the outcome of its last run.
type ImporterRun struct {
	Cursor        *time.Time // usage is imported up to here; nil before the first success
	LastRunAt     *time.Time
	LastSuccessAt *time.Time
	LastError     string
	LastImported  int
	RunningSince  *time.Time
}

const integrationColumns = `i.name, i.enabled, i.credentials, i.updated_at,
	(s.cursor->>'until')::timestamptz, s.last_run_at, s.last_success_at, coalesce(s.last_error, ''),
	coalesce(s.last_imported, 0), s.running_since`

func scanIntegration(r pgx.Row) (Integration, error) {
	var i Integration
	err := r.Scan(&i.Name, &i.Enabled, &i.Credentials, &i.UpdatedAt,
		&i.Run.Cursor, &i.Run.LastRunAt, &i.Run.LastSuccessAt, &i.Run.LastError, &i.Run.LastImported, &i.Run.RunningSince)
	return i, err
}

// Integrations returns every configured integration, by name.
func (s *Store) Integrations(ctx context.Context) ([]Integration, error) {
	rows, err := s.db.Query(ctx, `SELECT `+integrationColumns+`
		FROM integrations i LEFT JOIN importer_state s ON s.importer = i.name
		WHERE i.org_id = $1 ORDER BY i.name`, s.orgID)
	if err != nil {
		return nil, fmt.Errorf("list integrations: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Integration, error) { return scanIntegration(r) })
}

// Integration returns one integration, or ErrNotFound.
func (s *Store) Integration(ctx context.Context, name string) (Integration, error) {
	i, err := scanIntegration(s.db.QueryRow(ctx, `SELECT `+integrationColumns+`
		FROM integrations i LEFT JOIN importer_state s ON s.importer = i.name
		WHERE i.org_id = $1 AND i.name = $2`, s.orgID, name))
	if errors.Is(err, pgx.ErrNoRows) {
		return Integration{}, ErrNotFound
	}
	return i, err
}

// SaveIntegration creates or changes an integration. A nil enabled or nil
// credentials leaves that part as it is. fields names the credential fields
// that changed, for the audit log; their values are never logged.
func (s *Store) SaveIntegration(ctx context.Context, by, name string, enabled *bool, credentials []byte, fields []string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			INSERT INTO integrations (org_id, name, enabled, credentials) VALUES ($1, $2, coalesce($3, false), $4)
			ON CONFLICT (org_id, name) DO UPDATE SET
				enabled = coalesce($3, integrations.enabled),
				credentials = coalesce($4, integrations.credentials),
				updated_at = now()`, s.orgID, name, enabled, credentials); err != nil {
			return fmt.Errorf("save integration: %w", err)
		}
		return audit(ctx, tx, by, "integration.save", map[string]any{"integration": name, "enabled": enabled, "credential_fields": fields})
	})
}

// DeleteIntegration removes an integration, its credentials and its cursor.
// Usage it imported stays.
func (s *Store) DeleteIntegration(ctx context.Context, by, name string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM integrations WHERE org_id = $1 AND name = $2`, s.orgID, name)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `DELETE FROM importer_state WHERE importer = $1`, name); err != nil {
			return err
		}
		return audit(ctx, tx, by, "integration.delete", map[string]any{"integration": name})
	})
}

// ClaimRun marks an importer as running at now and returns its cursor. ok is
// false when another run holds it; a claim older than stale is taken over, so
// a crashed run cannot block the importer for good.
func (s *Store) ClaimRun(ctx context.Context, name string, now time.Time, stale time.Duration) (cursor *time.Time, ok bool, err error) {
	if _, err := s.db.Exec(ctx, `INSERT INTO importer_state (importer) VALUES ($1) ON CONFLICT (importer) DO NOTHING`, name); err != nil {
		return nil, false, fmt.Errorf("claim run: %w", err)
	}
	err = s.db.QueryRow(ctx, `
		UPDATE importer_state SET running_since = $2
		WHERE importer = $1 AND (running_since IS NULL OR running_since < $3)
		RETURNING (cursor->>'until')::timestamptz`, name, now, now.Add(-stale)).Scan(&cursor)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("claim run: %w", err)
	}
	if cursor != nil {
		c := cursor.UTC()
		cursor = &c
	}
	return cursor, true, nil
}

// FinishRun records a run's outcome at now and releases the claim. On success
// (runErr == "") the cursor moves to until.
func (s *Store) FinishRun(ctx context.Context, name string, now, until time.Time, imported int, runErr string) error {
	var err error
	if runErr == "" {
		_, err = s.db.Exec(ctx, `UPDATE importer_state SET running_since = NULL, last_run_at = $2, last_success_at = $2,
			last_error = NULL, last_imported = $3, cursor = jsonb_build_object('until', $4::timestamptz) WHERE importer = $1`,
			name, now, imported, until.UTC())
	} else {
		_, err = s.db.Exec(ctx, `UPDATE importer_state SET running_since = NULL, last_run_at = $2, last_error = $3 WHERE importer = $1`,
			name, now, runErr)
	}
	if err != nil {
		return fmt.Errorf("finish run: %w", err)
	}
	return nil
}
