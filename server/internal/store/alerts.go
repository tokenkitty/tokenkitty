package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

// Alert kinds.
const (
	AlertBudget  = "budget_threshold"
	AlertRunaway = "runaway_session"
)

// Alert delivery states (D57).
const (
	AlertPending    = "pending"     // claimed, not delivered yet
	AlertSent       = "sent"        // every channel accepted it
	AlertFailed     = "failed"      // at least one channel failed; retried a few times
	AlertNoChannels = "no_channels" // recorded in the history only
	AlertSuperseded = "superseded"  // a higher threshold crossed in the same run was sent instead
)

// Alert is one entry in the alert history.
type Alert struct {
	ID        string
	Kind      string
	RefID     string // the budget id, or "<source>:<session id>"
	PeriodKey string // the budget period ("2026-12"), or "session"
	Threshold int    // percent for budgets, 0 for runaway sessions
	Title     string
	Text      string
	Data      map[string]any
	Status    string
	Channels  []string // channels still to deliver to
	Attempts  int
	LastError string
	CreatedAt time.Time
	SentAt    *time.Time
}

// AlertClaim is a new alert. Status is AlertPending unless set; with no
// channels it is AlertNoChannels.
type AlertClaim struct {
	Kind      string
	RefID     string
	PeriodKey string
	Threshold int
	Title     string
	Text      string
	Data      map[string]any
	Channels  []string
	Status    string
}

type alertPayload struct {
	Title string         `json:"title"`
	Text  string         `json:"text"`
	Data  map[string]any `json:"data,omitempty"`
}

const alertColumns = `id::text, kind, ref_id, period_key, threshold, payload, status, pending_channels, attempts, last_error, created_at, sent_at`

func scanAlert(r pgx.Row) (Alert, error) {
	var a Alert
	var payload, channels []byte
	if err := r.Scan(&a.ID, &a.Kind, &a.RefID, &a.PeriodKey, &a.Threshold, &payload, &a.Status, &channels, &a.Attempts, &a.LastError, &a.CreatedAt, &a.SentAt); err != nil {
		return Alert{}, err
	}
	var p alertPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return Alert{}, fmt.Errorf("alert payload: %w", err)
	}
	a.Title, a.Text, a.Data = p.Title, p.Text, p.Data
	if err := json.Unmarshal(channels, &a.Channels); err != nil {
		return Alert{}, fmt.Errorf("alert channels: %w", err)
	}
	a.Channels = nonNil(a.Channels)
	a.CreatedAt = a.CreatedAt.UTC()
	if a.SentAt != nil {
		t := a.SentAt.UTC()
		a.SentAt = &t
	}
	return a, nil
}

// ClaimAlert records an alert unless the same one (kind, ref, period and
// threshold) was recorded before. It reports whether this call recorded it:
// only then may the caller deliver it, so each alert goes out once.
func (s *Store) ClaimAlert(ctx context.Context, c AlertClaim, now time.Time) (Alert, bool, error) {
	status := c.Status
	if status == "" {
		status = AlertPending
	}
	channels := nonNil(c.Channels)
	if len(channels) == 0 && status == AlertPending {
		status = AlertNoChannels
	}
	if status != AlertPending {
		channels = []string{}
	}
	payload, err := json.Marshal(alertPayload{Title: c.Title, Text: c.Text, Data: c.Data})
	if err != nil {
		return Alert{}, false, err
	}
	pending, _ := json.Marshal(channels)
	a, err := scanAlert(s.db.QueryRow(ctx, `INSERT INTO alert_events (id, org_id, kind, ref_id, period_key, threshold, payload, status, pending_channels, created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
		ON CONFLICT (kind, ref_id, period_key, threshold) DO NOTHING
		RETURNING `+alertColumns, id.New(), s.orgID, c.Kind, c.RefID, c.PeriodKey, c.Threshold, payload, status, pending, now.UTC()))
	if errors.Is(err, pgx.ErrNoRows) {
		return Alert{}, false, nil
	}
	if err != nil {
		return Alert{}, false, fmt.Errorf("claim alert: %w", err)
	}
	return a, true, nil
}

// RecordDelivery stores the result of one delivery attempt: the channels that
// still failed (none means sent) and their error.
func (s *Store) RecordDelivery(ctx context.Context, alertID string, failed []string, lastError string, now time.Time) error {
	status := AlertSent
	var sentAt *time.Time
	if len(failed) > 0 {
		status = AlertFailed
	} else {
		t := now.UTC()
		sentAt = &t
	}
	pending, _ := json.Marshal(nonNil(failed))
	tag, err := s.db.Exec(ctx, `UPDATE alert_events SET status = $3, pending_channels = $4, attempts = attempts + 1, last_error = $5, sent_at = $6
		WHERE org_id = $1 AND id::text = $2`, s.orgID, alertID, status, pending, lastError, sentAt)
	if err != nil {
		return fmt.Errorf("record delivery: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// DueAlerts returns alerts to (re)deliver: pending or failed, tried fewer than
// maxAttempts times, and recorded after since. Oldest first.
func (s *Store) DueAlerts(ctx context.Context, since time.Time, maxAttempts int) ([]Alert, error) {
	rows, err := s.db.Query(ctx, `SELECT `+alertColumns+` FROM alert_events
		WHERE org_id = $1 AND status IN ('pending', 'failed') AND attempts < $2 AND created_at >= $3
		ORDER BY created_at, id LIMIT 200`, s.orgID, maxAttempts, since.UTC())
	if err != nil {
		return nil, fmt.Errorf("due alerts: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Alert, error) { return scanAlert(r) })
}

// ListAlerts returns the alert history, newest first.
func (s *Store) ListAlerts(ctx context.Context, limit int) ([]Alert, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(ctx, `SELECT `+alertColumns+` FROM alert_events WHERE org_id = $1
		ORDER BY created_at DESC, threshold DESC, id DESC LIMIT $2`, s.orgID, limit)
	if err != nil {
		return nil, fmt.Errorf("list alerts: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Alert, error) { return scanAlert(r) })
}

// RunawayRule is the org's runaway-session rule. An empty MaxSessionUSD or a
// zero MaxTokensPerHour turns that limit off.
type RunawayRule struct {
	MaxSessionUSD    string // "50.00"
	MaxTokensPerHour int64
	Channels         []string
	UpdatedAt        *time.Time
}

// Enabled reports whether any limit is set.
func (r RunawayRule) Enabled() bool { return r.MaxSessionUSD != "" || r.MaxTokensPerHour > 0 }

// GetRunawayRule returns the org's rule; with none set, every limit is off.
func (s *Store) GetRunawayRule(ctx context.Context) (RunawayRule, error) {
	var r RunawayRule
	var usd *string
	var rate *int64
	var channels []byte
	err := s.db.QueryRow(ctx, `SELECT max_session_usd::text, max_tokens_per_hour, channels, updated_at FROM runaway_rules WHERE org_id = $1`, s.orgID).
		Scan(&usd, &rate, &channels, &r.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return RunawayRule{Channels: []string{}}, nil
	}
	if err != nil {
		return RunawayRule{}, fmt.Errorf("runaway rule: %w", err)
	}
	if usd != nil {
		r.MaxSessionUSD = *usd
	}
	if rate != nil {
		r.MaxTokensPerHour = *rate
	}
	if err := json.Unmarshal(channels, &r.Channels); err != nil {
		return RunawayRule{}, err
	}
	r.Channels = nonNil(r.Channels)
	if r.UpdatedAt != nil {
		t := r.UpdatedAt.UTC()
		r.UpdatedAt = &t
	}
	return r, nil
}

// SetRunawayRule replaces the org's rule. Inputs are validated by the caller;
// the store checks the channels exist.
func (s *Store) SetRunawayRule(ctx context.Context, by string, r RunawayRule) (RunawayRule, error) {
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if err := s.checkChannels(ctx, tx, r.Channels); err != nil {
			return err
		}
		var usd *string
		if r.MaxSessionUSD != "" {
			usd = &r.MaxSessionUSD
		}
		var rate *int64
		if r.MaxTokensPerHour > 0 {
			rate = &r.MaxTokensPerHour
		}
		channels, _ := json.Marshal(nonNil(r.Channels))
		if _, err := tx.Exec(ctx, `INSERT INTO runaway_rules (org_id, max_session_usd, max_tokens_per_hour, channels, updated_at)
			VALUES ($1, $2::numeric, $3, $4, now())
			ON CONFLICT (org_id) DO UPDATE SET max_session_usd = EXCLUDED.max_session_usd,
				max_tokens_per_hour = EXCLUDED.max_tokens_per_hour, channels = EXCLUDED.channels, updated_at = now()`,
			s.orgID, usd, rate, channels); err != nil {
			return err
		}
		return audit(ctx, tx, by, "runaway_rule.update", map[string]any{"max_session_usd": usd, "max_tokens_per_hour": rate})
	})
	if err != nil {
		return RunawayRule{}, err
	}
	return s.GetRunawayRule(ctx)
}

// RunawaySession is a session over a runaway limit (metadata only). Its cost is
// the session cost, not reconciled with vendor billing (D16).
type RunawaySession struct {
	Source, SessionID, Tool, Repo string
	Person                        string // display name, or "" when the actor is unassigned
	FirstSeen, LastSeen           time.Time
	TotalTokens, TokensPerHour    int64
	CostUSD                       string // 2 decimals
	OverCost, OverRate            bool
}

// RefID is the alert reference for a session.
func (r RunawaySession) RefID() string { return r.Source + ":" + r.SessionID }

// RunawaySessions returns sessions active since `since` that break the rule and
// have not alerted yet. Tokens per hour count at least one hour, so a short
// burst is not extrapolated.
func (s *Store) RunawaySessions(ctx context.Context, r RunawayRule, since time.Time) ([]RunawaySession, error) {
	if !r.Enabled() {
		return nil, nil
	}
	var usd *string
	if r.MaxSessionUSD != "" {
		usd = &r.MaxSessionUSD
	}
	var rate *int64
	if r.MaxTokensPerHour > 0 {
		rate = &r.MaxTokensPerHour
	}
	rows, err := s.db.Query(ctx, `
		WITH ss AS (
			SELECT s.source, s.session_id, s.tool, s.repo, coalesce(p.display_name, '') AS person,
			       s.first_seen_at, s.last_seen_at, s.total_tokens, s.cost_usd,
			       floor(s.total_tokens / greatest(extract(epoch FROM s.last_seen_at - s.first_seen_at) / 3600, 1))::bigint AS rate
			FROM sessions s
			JOIN actors a ON a.id = s.actor_id
			LEFT JOIN people p ON p.id = a.person_id
			WHERE s.org_id = $1 AND s.last_seen_at >= $2
		)
		SELECT source, session_id, tool, repo, person, first_seen_at, last_seen_at, total_tokens, rate,
		       round(cost_usd, 2)::text, coalesce(cost_usd >= $3::numeric, false), coalesce(rate >= $4::bigint, false)
		FROM ss
		WHERE (cost_usd >= $3::numeric OR rate >= $4::bigint)
		  AND NOT EXISTS (SELECT 1 FROM alert_events e WHERE e.kind = 'runaway_session' AND e.ref_id = ss.source || ':' || ss.session_id)
		ORDER BY last_seen_at, source, session_id
		LIMIT 100`, s.orgID, since.UTC(), usd, rate)
	if err != nil {
		return nil, fmt.Errorf("runaway sessions: %w", err)
	}
	return pgx.CollectRows(rows, func(row pgx.CollectableRow) (RunawaySession, error) {
		var x RunawaySession
		err := row.Scan(&x.Source, &x.SessionID, &x.Tool, &x.Repo, &x.Person, &x.FirstSeen, &x.LastSeen, &x.TotalTokens, &x.TokensPerHour,
			&x.CostUSD, &x.OverCost, &x.OverRate)
		x.FirstSeen, x.LastSeen = x.FirstSeen.UTC(), x.LastSeen.UTC()
		return x, err
	})
}
