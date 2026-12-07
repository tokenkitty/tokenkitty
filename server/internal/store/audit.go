package store

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// AuditEntry is one change or security event (D65).
type AuditEntry struct {
	ID        int64
	At        time.Time
	UserEmail string // "" for the server's command line, its first start, or an unknown sign-in
	// UserDeleted: a signed-in user did it, and their account has since been deleted.
	UserDeleted bool
	Action      string // e.g. budget.create, auth.login_failed
	Details     map[string]any
}

// ListAudit returns the audit log, newest first: up to limit entries older
// than the entry with id before (0 starts at the newest).
func (s *Store) ListAudit(ctx context.Context, limit int, before int64) ([]AuditEntry, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(ctx, `
		SELECT a.id, a.at, coalesce(u.email, ''), a.user_id IS NOT NULL AND u.id IS NULL, a.action, coalesce(a.details, '{}'::jsonb)
		FROM audit_log a LEFT JOIN users u ON u.id = a.user_id
		WHERE ($2 = 0 OR a.id < $2)
		ORDER BY a.id DESC
		LIMIT $1`, limit, before)
	if err != nil {
		return nil, fmt.Errorf("list audit: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (AuditEntry, error) {
		var e AuditEntry
		var details []byte
		if err := r.Scan(&e.ID, &e.At, &e.UserEmail, &e.UserDeleted, &e.Action, &details); err != nil {
			return e, err
		}
		e.At = e.At.UTC()
		if err := json.Unmarshal(details, &e.Details); err != nil || e.Details == nil {
			e.Details = map[string]any{}
		}
		return e, nil
	})
}
