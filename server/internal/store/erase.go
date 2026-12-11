package store

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

// ErrConfirmName means the name typed to confirm an erase is not the person's name.
var ErrConfirmName = errors.New("confirmation does not match the person's name")

// EraseOptions says how a person is erased (D73).
type EraseOptions struct {
	// ConfirmName must equal the person's display name (ignoring surrounding
	// spaces), so an erase is never one stray request away.
	ConfirmName string
	// RemoveTotals also deletes the person's daily cost rows, so the company's
	// historical totals go down by what they cost. Without it those rows stay,
	// attached to one anonymous actor, and the totals still add up.
	RemoveTotals bool
}

// EraseResult counts what an erase removed. It carries no names: it is what
// the audit log keeps.
type EraseResult struct {
	Events         int64 `json:"events"`
	Sessions       int64 `json:"sessions"`
	DailyRows      int64 `json:"daily_rows"`
	Actors         int64 `json:"actors"`
	DevicesRevoked int64 `json:"devices_revoked"`
	Alerts         int64 `json:"alerts"`
	Budgets        int64 `json:"budgets"`
	PullRequests   int64 `json:"pull_requests"`
	RemovedTotals  bool  `json:"removed_totals"`
}

// ErasePerson removes what identifies a person and the usage detail behind them,
// in one transaction, and records it in the audit log (counts only).
//
// It deletes the person, their raw usage events, their sessions and the alerts
// about those sessions, budgets set for them, and every device, email, key and
// login linked to them. Their devices stay in the table as revoked, so a
// collector that keeps sending is refused. Their name and email are cleared as
// the author of pull requests.
//
// Their daily cost rows stay by default, merged into one anonymous actor
// ("erased:...") that shows as Unassigned and is hidden from the actor lists;
// one actor, not one per identifier, so the rule that local and vendor usage
// of the same person are not both counted (D6) keeps working. With
// RemoveTotals they are deleted too.
//
// ErrNotFound means there is no such person; ErrConfirmName that the name does
// not match. Usage that arrives again later (a vendor import that still lists
// the person, a device that was not revoked) creates new unassigned actors:
// remove access at the source as well.
func (s *Store) ErasePerson(ctx context.Context, by, personID string, opts EraseOptions) (EraseResult, error) {
	var res EraseResult
	res.RemovedTotals = opts.RemoveTotals
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		p, err := s.person(ctx, tx, personID)
		if err != nil {
			return err
		}
		if strings.TrimSpace(opts.ConfirmName) != p.DisplayName {
			return ErrConfirmName
		}

		// the person's actors, while they are still linked
		const mine = `(SELECT id FROM actors WHERE org_id = $1 AND person_id::text = $2)`
		count := func(q string, args ...any) (int64, error) {
			tag, err := tx.Exec(ctx, q, args...)
			return tag.RowsAffected(), err
		}
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM actors WHERE org_id = $1 AND person_id::text = $2`, s.orgID, personID).Scan(&res.Actors); err != nil {
			return err
		}

		// alerts about their sessions, and about budgets set for them
		a1, err := count(`DELETE FROM alert_events WHERE org_id = $1 AND kind = 'runaway_session'
			AND ref_id IN (SELECT source || ':' || session_id FROM sessions WHERE org_id = $1 AND actor_id IN `+mine+`)`, s.orgID, personID)
		if err != nil {
			return err
		}
		a2, err := count(`DELETE FROM alert_events WHERE org_id = $1 AND kind = 'budget_threshold'
			AND ref_id IN (SELECT id::text FROM budgets WHERE org_id = $1 AND scope = 'person' AND scope_id = $2)`, s.orgID, personID)
		if err != nil {
			return err
		}
		res.Alerts = a1 + a2
		if res.Budgets, err = count(`DELETE FROM budgets WHERE org_id = $1 AND scope = 'person' AND scope_id = $2`, s.orgID, personID); err != nil {
			return err
		}

		// the detail
		if res.Events, err = count(`DELETE FROM usage_events WHERE org_id = $1 AND actor_id IN `+mine, s.orgID, personID); err != nil {
			return err
		}
		if res.Sessions, err = count(`DELETE FROM sessions WHERE org_id = $1 AND actor_id IN `+mine, s.orgID, personID); err != nil {
			return err
		}

		// who they were on pull requests
		if res.PullRequests, err = count(`UPDATE pull_requests SET author_login = NULL, author_email = NULL
			WHERE org_id = $1 AND (lower(author_login) IN (SELECT substring(value FROM 8) FROM actors
			                              WHERE org_id = $1 AND person_id::text = $2 AND kind = 'github_login' AND value LIKE 'github:%')
			   OR lower(author_email) IN (SELECT lower(value) FROM actors WHERE org_id = $1 AND person_id::text = $2 AND kind = 'email'
			                              UNION SELECT lower(primary_email) FROM people WHERE org_id = $1 AND id::text = $2 AND primary_email IS NOT NULL))`,
			s.orgID, personID); err != nil {
			return err
		}

		// their devices stop being accepted, and forget the machine's name
		if res.DevicesRevoked, err = count(`UPDATE devices SET revoked_at = coalesce(revoked_at, now()), hostname_hash = NULL
			WHERE org_id = $1 AND id::text IN (SELECT value FROM actors WHERE org_id = $1 AND person_id::text = $2 AND kind = 'device')`,
			s.orgID, personID); err != nil {
			return err
		}

		// the daily cost rows: deleted, or merged into one anonymous actor
		if opts.RemoveTotals {
			if res.DailyRows, err = count(`DELETE FROM usage_daily WHERE org_id = $1 AND actor_id IN `+mine, s.orgID, personID); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `DELETE FROM plan_usage WHERE org_id = $1 AND actor_id IN `+mine, s.orgID, personID); err != nil {
				return err
			}
		} else {
			erased := id.New()
			if _, err = tx.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value) VALUES ($1, $2, 'unknown', 'erased:' || $3::text)`, erased, s.orgID, erased); err != nil {
				return err
			}
			if res.DailyRows, err = count(`
				INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode,
					input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, reasoning_tokens,
					requests, event_count, cost_reported_usd, cost_estimated_usd, estimated_event_count, unpriced_event_count)
				SELECT org_id, day, source, tool, origin, $3::uuid, repo, model, billing_mode,
					sum(input_tokens), sum(output_tokens), sum(cache_read_tokens), sum(cache_write_tokens), sum(cache_write_1h_tokens), sum(reasoning_tokens),
					sum(requests), sum(event_count), sum(cost_reported_usd), sum(cost_estimated_usd), sum(estimated_event_count), sum(unpriced_event_count)
				FROM usage_daily WHERE org_id = $1 AND actor_id IN `+mine+`
				GROUP BY org_id, day, source, tool, origin, repo, model, billing_mode`, s.orgID, personID, erased); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `
				INSERT INTO plan_usage (org_id, month, actor_id, tool, plan, billing_mode, event_count)
				SELECT org_id, month, $3::uuid, tool, plan, billing_mode, sum(event_count)
				FROM plan_usage WHERE org_id = $1 AND actor_id IN `+mine+`
				GROUP BY org_id, month, tool, plan, billing_mode`, s.orgID, personID, erased); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `DELETE FROM usage_daily WHERE org_id = $1 AND actor_id IN `+mine, s.orgID, personID); err != nil {
				return err
			}
			if _, err = tx.Exec(ctx, `DELETE FROM plan_usage WHERE org_id = $1 AND actor_id IN `+mine, s.orgID, personID); err != nil {
				return err
			}
		}

		// the identifiers themselves, the account link and the person
		if _, err = tx.Exec(ctx, `DELETE FROM actors WHERE org_id = $1 AND person_id::text = $2`, s.orgID, personID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE users SET person_id = NULL WHERE person_id::text = $1`, personID); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `DELETE FROM people WHERE org_id = $1 AND id::text = $2`, s.orgID, personID); err != nil {
			return err
		}
		return audit(ctx, tx, by, "person.erase", map[string]any{"person_id": personID, "result": res})
	})
	if err != nil {
		return EraseResult{}, fmt.Errorf("erase person: %w", err)
	}
	return res, nil
}
