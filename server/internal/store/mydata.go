package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// StoredEvent is one usage_events row exactly as stored (M4.4, D62), so a
// developer can see every field kept about their usage.
type StoredEvent struct {
	EventID, Source, Tool, Origin, Granularity string
	OccurredAt                                 time.Time
	SessionID, Repo, Model, Provider           string
	ActorKind, ActorValue                      string // who the event is attributed to
	InputTokens, OutputTokens                  int64
	CacheReadTokens, CacheWriteTokens          int64
	CacheWrite1hTokens, ReasoningTokens        int64
	Requests                                   int64
	CostReportedUSD, CostEstimatedUSD          *string // nil when not known
	PricingVersion, BillingMode, Plan          string
	CollectorVersion, SourceVersion            string
	IngestedAt                                 time.Time
}

// MyData is everything stored about one person.
type MyData struct {
	DisplayName, PrimaryEmail, TeamName string
	Actors                              []Actor // devices, emails, keys and logins linked to the person
	Events                              int64   // raw usage events kept
	FirstEvent, LastEvent               *time.Time
	Recent                              []StoredEvent // newest first
}

// MyData returns what is stored about a person: their linked identities and
// their most recent raw usage events, field by field. ErrNotFound when the
// person does not exist.
func (s *Store) MyData(ctx context.Context, personID string, recent int) (MyData, error) {
	var d MyData
	err := s.db.QueryRow(ctx, `SELECT p.display_name, coalesce(p.primary_email, ''), coalesce(t.name, '')
		FROM people p LEFT JOIN teams t ON t.id = p.team_id
		WHERE p.org_id = $1 AND p.id::text = $2`, s.orgID, personID).Scan(&d.DisplayName, &d.PrimaryEmail, &d.TeamName)
	if errors.Is(err, pgx.ErrNoRows) {
		return MyData{}, ErrNotFound
	}
	if err != nil {
		return MyData{}, fmt.Errorf("my data: %w", err)
	}

	rows, err := s.db.Query(ctx, `SELECT `+actorColumns+actorFrom+`
		WHERE a.org_id = $1 AND a.person_id::text = $2
		ORDER BY 8 DESC, a.first_seen_at DESC, a.id`, s.orgID, personID)
	if err != nil {
		return MyData{}, fmt.Errorf("my actors: %w", err)
	}
	if d.Actors, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (Actor, error) { return scanActor(r) }); err != nil {
		return MyData{}, fmt.Errorf("my actors: %w", err)
	}

	if err := s.db.QueryRow(ctx, `SELECT count(*), min(e.occurred_at), max(e.occurred_at)
		FROM usage_events e JOIN actors a ON a.id = e.actor_id
		WHERE e.org_id = $1 AND a.person_id::text = $2`, s.orgID, personID).Scan(&d.Events, &d.FirstEvent, &d.LastEvent); err != nil {
		return MyData{}, fmt.Errorf("my events: %w", err)
	}

	rows, err = s.db.Query(ctx, `
		SELECT e.event_id, e.source, e.tool, e.origin, e.granularity, e.occurred_at,
		       coalesce(e.session_id, ''), e.repo, e.model, e.provider, a.kind, a.value,
		       e.input_tokens, e.output_tokens, e.cache_read_tokens, e.cache_write_tokens, e.cache_write_1h_tokens,
		       e.reasoning_tokens, e.requests,
		       e.cost_reported_usd::text, e.cost_estimated_usd::text, coalesce(e.pricing_version, ''), e.billing_mode, e.plan,
		       coalesce(e.collector_version, ''), coalesce(e.source_version, ''), e.ingested_at
		FROM usage_events e JOIN actors a ON a.id = e.actor_id
		WHERE e.org_id = $1 AND a.person_id::text = $2
		ORDER BY e.occurred_at DESC, e.event_id
		LIMIT $3`, s.orgID, personID, recent)
	if err != nil {
		return MyData{}, fmt.Errorf("my recent events: %w", err)
	}
	d.Recent, err = pgx.CollectRows(rows, func(r pgx.CollectableRow) (StoredEvent, error) {
		var e StoredEvent
		err := r.Scan(&e.EventID, &e.Source, &e.Tool, &e.Origin, &e.Granularity, &e.OccurredAt,
			&e.SessionID, &e.Repo, &e.Model, &e.Provider, &e.ActorKind, &e.ActorValue,
			&e.InputTokens, &e.OutputTokens, &e.CacheReadTokens, &e.CacheWriteTokens, &e.CacheWrite1hTokens,
			&e.ReasoningTokens, &e.Requests,
			&e.CostReportedUSD, &e.CostEstimatedUSD, &e.PricingVersion, &e.BillingMode, &e.Plan,
			&e.CollectorVersion, &e.SourceVersion, &e.IngestedAt)
		e.OccurredAt, e.IngestedAt = e.OccurredAt.UTC(), e.IngestedAt.UTC()
		return e, err
	})
	if err != nil {
		return MyData{}, fmt.Errorf("my recent events: %w", err)
	}
	return d, nil
}
