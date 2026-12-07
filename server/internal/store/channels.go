package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

// Channel is where alerts go: a Slack incoming webhook, a webhook or email.
// Config is sealed (D56); Hint is a masked target for lists.
type Channel struct {
	ID        string
	Kind      string
	Name      string
	Config    []byte
	Hint      string
	CreatedAt time.Time
}

// ErrNoChannel means a budget names a channel that does not exist.
var ErrNoChannel = errors.New("no such notification channel")

const channelColumns = `c.id::text, c.kind, c.name, c.config, c.hint, c.created_at`

func scanChannel(r pgx.Row) (Channel, error) {
	var c Channel
	err := r.Scan(&c.ID, &c.Kind, &c.Name, &c.Config, &c.Hint, &c.CreatedAt)
	return c, err
}

// ListChannels returns every channel, by name.
func (s *Store) ListChannels(ctx context.Context) ([]Channel, error) {
	rows, err := s.db.Query(ctx, `SELECT `+channelColumns+` FROM notification_channels c WHERE c.org_id = $1 ORDER BY lower(c.name), c.id`, s.orgID)
	if err != nil {
		return nil, fmt.Errorf("list channels: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Channel, error) { return scanChannel(r) })
}

// GetChannel returns one channel, or ErrNotFound.
func (s *Store) GetChannel(ctx context.Context, channelID string) (Channel, error) {
	c, err := scanChannel(s.db.QueryRow(ctx, `SELECT `+channelColumns+` FROM notification_channels c WHERE c.org_id = $1 AND c.id::text = $2`, s.orgID, channelID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Channel{}, ErrNotFound
	}
	return c, err
}

// CreateChannel stores a channel with its sealed config.
func (s *Store) CreateChannel(ctx context.Context, by, kind, name string, config []byte, hint string) (Channel, error) {
	var out Channel
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		channelID := id.New()
		if _, err := tx.Exec(ctx, `INSERT INTO notification_channels (id, org_id, kind, name, config, hint) VALUES ($1, $2, $3, $4, $5, $6)`,
			channelID, s.orgID, kind, name, config, hint); err != nil {
			return err
		}
		if err := audit(ctx, tx, by, "channel.create", map[string]any{"channel_id": channelID, "kind": kind}); err != nil {
			return err
		}
		var err error
		out, err = scanChannel(tx.QueryRow(ctx, `SELECT `+channelColumns+` FROM notification_channels c WHERE c.id = $1`, channelID))
		return err
	})
	return out, err
}

// UpdateChannel renames a channel or replaces its config (nil leaves it).
func (s *Store) UpdateChannel(ctx context.Context, by, channelID string, name *string, config []byte, hint string) (Channel, error) {
	var out Channel
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE notification_channels SET name = coalesce($3, name), config = coalesce($4, config),
			hint = CASE WHEN $4::bytea IS NULL THEN hint ELSE $5 END, updated_at = now()
			WHERE org_id = $1 AND id::text = $2`, s.orgID, channelID, name, config, hint)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if err := audit(ctx, tx, by, "channel.update", map[string]any{"channel_id": channelID, "config_changed": config != nil}); err != nil {
			return err
		}
		out, err = scanChannel(tx.QueryRow(ctx, `SELECT `+channelColumns+` FROM notification_channels c WHERE c.id::text = $1`, channelID))
		return err
	})
	return out, err
}

// DeleteChannel removes a channel, and from every budget and runaway rule that used it.
func (s *Store) DeleteChannel(ctx context.Context, by, channelID string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM notification_channels WHERE org_id = $1 AND id::text = $2`, s.orgID, channelID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if _, err := tx.Exec(ctx, `UPDATE budgets SET channels = channels - $2 WHERE org_id = $1 AND channels ? $2`, s.orgID, channelID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE runaway_rules SET channels = channels - $2 WHERE org_id = $1 AND channels ? $2`, s.orgID, channelID); err != nil {
			return err
		}
		return audit(ctx, tx, by, "channel.delete", map[string]any{"channel_id": channelID})
	})
}

// checkChannels verifies that every id names one of the org's channels.
func (s *Store) checkChannels(ctx context.Context, tx pgx.Tx, ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM notification_channels WHERE org_id = $1 AND id::text = ANY($2)`, s.orgID, ids).Scan(&n); err != nil {
		return err
	}
	if n != len(ids) {
		return ErrNoChannel
	}
	return nil
}
