package store

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/tokenkitty/tokenkitty/internal/id"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// IngestResult counts what happened to a batch.
type IngestResult struct {
	Accepted   int // new events, or events whose values changed
	Duplicates int // events already stored with the same values
	Rejected   int // imported events that failed validation (IngestImported only)
}

// row is one usage_events row: the event, who it belongs to, and our estimate.
type row struct {
	ev        event.UsageEvent
	deviceID  string // "" for api events
	actorID   string
	estimated *event.Money // nil when the model has no price
	pricing   string
}

// Ingest stores events sent by device d and updates the daily rollup and
// sessions in the same transaction. Events are upserted on event_id: sending
// the same events again changes nothing, and a changed event replaces its old
// contribution to the rollups.
//
// When an event arrives again (a resumed or forked session, or a later read
// of a streaming response), identity fields (time, session, repo, device,
// actor) come from the earliest copy and token counts from the most complete
// copy, the one with the most output tokens.
func (s *Store) Ingest(ctx context.Context, d Device, events []event.UsageEvent) (IngestResult, error) {
	return s.ingest(ctx, len(events), false, func(context.Context, pgx.Tx) ([]row, error) {
		rows := make([]row, len(events))
		for i, e := range events {
			rows[i] = row{ev: e, deviceID: d.ID, actorID: d.ActorID}
		}
		return rows, nil
	})
}

// ingest is the transaction shared by every way events arrive. prepare builds
// the rows inside the transaction (an importer resolves actors there). With
// replace, a stored event is replaced by the new copy instead of merged: a
// vendor's latest numbers are the corrected ones.
func (s *Store) ingest(ctx context.Context, n int, replace bool, prepare func(context.Context, pgx.Tx) ([]row, error)) (IngestResult, error) {
	var res IngestResult
	if n == 0 {
		return res, nil
	}
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		res = IngestResult{}
		// one batch at a time per org keeps the rollups consistent
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('tokenkitty:ingest:' || $1))`, s.orgID); err != nil {
			return err
		}
		var tz string
		if err := tx.QueryRow(ctx, `SELECT reporting_tz FROM orgs WHERE id = $1`, s.orgID).Scan(&tz); err != nil {
			return fmt.Errorf("read org time zone: %w", err)
		}
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return fmt.Errorf("org time zone %q: %w", tz, err)
		}

		incoming, err := prepare(ctx, tx)
		if err != nil {
			return err
		}
		ids := make([]string, len(incoming))
		for i, r := range incoming {
			ids[i] = r.ev.EventID
		}
		current, err := s.loadEvents(ctx, tx, ids)
		if err != nil {
			return err
		}

		deltas := newDeltas()
		batch := &pgx.Batch{}
		for _, next := range incoming {
			old, had := current[next.ev.EventID]
			if had {
				if !replace {
					next = mergeRows(old, next)
				}
				if sameEvent(old, next) {
					res.Duplicates++
					continue
				}
				deltas.add(old, -1, loc)
			}
			s.estimate(&next)
			deltas.add(next, +1, loc)
			queueUpsertEvent(batch, s.orgID, next)
			current[next.ev.EventID] = next
			res.Accepted++
		}
		deltas.queue(batch, s.orgID)

		br := tx.SendBatch(ctx, batch)
		for range batch.Len() {
			if _, err := br.Exec(); err != nil {
				_ = br.Close()
				return fmt.Errorf("write batch: %w", err)
			}
		}
		return br.Close()
	})
	if err != nil {
		return IngestResult{}, fmt.Errorf("ingest: %w", err)
	}
	return res, nil
}

func (s *Store) estimate(r *row) {
	r.estimated = nil
	r.pricing = ""
	if s.prices == nil {
		return
	}
	r.pricing = "pricing.yaml@" + s.prices.Snapshot
	if cost, ok := s.prices.Estimate(r.ev.Model, r.ev.OccurredAt, r.ev.Tokens); ok {
		r.estimated = &cost
	}
}

// mergeRows combines a stored event with a new copy of it.
func mergeRows(old, incoming row) row {
	earliest := old
	if incoming.ev.OccurredAt.Before(old.ev.OccurredAt) {
		earliest = incoming
	}
	counts, other := old, incoming
	if incoming.ev.Tokens.Output >= old.ev.Tokens.Output {
		counts, other = incoming, old
	}
	out := earliest
	out.ev.Tokens = counts.ev.Tokens
	out.ev.Requests = counts.ev.Requests
	out.ev.CostReportedUSD = counts.ev.CostReportedUSD
	out.ev.Model = counts.ev.Model
	out.ev.BillingMode, out.ev.Plan = counts.ev.BillingMode, counts.ev.Plan
	// a copy that knows how the usage was paid for beats one that does not,
	// so a re-scan can add a plan to older events but never remove it (D43)
	if out.ev.BillingMode == event.BillingUnknown && other.ev.BillingMode != event.BillingUnknown {
		out.ev.BillingMode, out.ev.Plan = other.ev.BillingMode, other.ev.Plan
	}
	out.estimated, out.pricing = old.estimated, old.pricing
	return out
}

// sameEvent reports whether two rows store the same values (ignoring our estimate).
func sameEvent(a, b row) bool {
	x, y := a.ev, b.ev
	return x.Source == y.Source && x.Tool == y.Tool && x.Origin == y.Origin && x.Granularity == y.Granularity &&
		x.OccurredAt.Equal(y.OccurredAt) && x.SessionID == y.SessionID && x.Repo == y.Repo && x.Model == y.Model &&
		x.Provider == y.Provider && x.Tokens == y.Tokens && x.Requests == y.Requests &&
		moneyEqual(x.CostReportedUSD, y.CostReportedUSD) && x.BillingMode == y.BillingMode && x.Plan == y.Plan &&
		x.CollectorVersion == y.CollectorVersion && x.SourceVersion == y.SourceVersion &&
		a.deviceID == b.deviceID && a.actorID == b.actorID
}

func moneyEqual(a, b *event.Money) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func (s *Store) loadEvents(ctx context.Context, tx pgx.Tx, ids []string) (map[string]row, error) {
	rows, err := tx.Query(ctx, `SELECT event_id, source, tool, origin, granularity, occurred_at, coalesce(session_id, ''),
		coalesce(device_id::text, ''), actor_id::text, repo, model, provider,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, reasoning_tokens, requests,
		cost_reported_usd::text, cost_estimated_usd::text, coalesce(pricing_version, ''), billing_mode, plan,
		coalesce(collector_version, ''), coalesce(source_version, '')
		FROM usage_events WHERE org_id = $1 AND event_id = ANY($2)`, s.orgID, ids)
	if err != nil {
		return nil, fmt.Errorf("load events: %w", err)
	}
	defer rows.Close()
	out := map[string]row{}
	for rows.Next() {
		var (
			r                   row
			e                   = &r.ev
			reported, estimated *string
			requests            int64
		)
		if err := rows.Scan(&e.EventID, &e.Source, &e.Tool, &e.Origin, &e.Granularity, &e.OccurredAt, &e.SessionID,
			&r.deviceID, &r.actorID, &e.Repo, &e.Model, &e.Provider,
			&e.Tokens.Input, &e.Tokens.Output, &e.Tokens.CacheRead, &e.Tokens.CacheWrite, &e.Tokens.CacheWrite1h, &e.Tokens.Reasoning, &requests,
			&reported, &estimated, &r.pricing, &e.BillingMode, &e.Plan, &e.CollectorVersion, &e.SourceVersion); err != nil {
			return nil, fmt.Errorf("load events: %w", err)
		}
		e.OccurredAt = e.OccurredAt.UTC()
		e.Requests = requests
		if e.CostReportedUSD, err = parseNumeric(reported); err != nil {
			return nil, err
		}
		if r.estimated, err = parseNumeric(estimated); err != nil {
			return nil, err
		}
		out[e.EventID] = r
	}
	return out, rows.Err()
}

func parseNumeric(s *string) (*event.Money, error) {
	if s == nil {
		return nil, nil
	}
	m, err := event.ParseMoney(*s)
	if err != nil {
		return nil, fmt.Errorf("read stored cost %q: %w", *s, err)
	}
	return &m, nil
}

func queueUpsertEvent(b *pgx.Batch, orgID string, r row) {
	e := r.ev
	b.Queue(`INSERT INTO usage_events (event_id, org_id, source, tool, origin, granularity, occurred_at, session_id,
		device_id, actor_id, repo, model, provider,
		input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, reasoning_tokens, requests,
		cost_reported_usd, cost_estimated_usd, pricing_version, billing_mode, collector_version, source_version, plan)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20,
		$21::numeric, $22::numeric, $23, $24, $25, $26, $27)
		ON CONFLICT (event_id) DO UPDATE SET
		source = EXCLUDED.source, tool = EXCLUDED.tool, origin = EXCLUDED.origin, granularity = EXCLUDED.granularity,
		occurred_at = EXCLUDED.occurred_at, session_id = EXCLUDED.session_id, device_id = EXCLUDED.device_id,
		actor_id = EXCLUDED.actor_id, repo = EXCLUDED.repo, model = EXCLUDED.model, provider = EXCLUDED.provider,
		input_tokens = EXCLUDED.input_tokens, output_tokens = EXCLUDED.output_tokens,
		cache_read_tokens = EXCLUDED.cache_read_tokens, cache_write_tokens = EXCLUDED.cache_write_tokens,
		cache_write_1h_tokens = EXCLUDED.cache_write_1h_tokens, reasoning_tokens = EXCLUDED.reasoning_tokens,
		requests = EXCLUDED.requests, cost_reported_usd = EXCLUDED.cost_reported_usd,
		cost_estimated_usd = EXCLUDED.cost_estimated_usd, pricing_version = EXCLUDED.pricing_version,
		billing_mode = EXCLUDED.billing_mode, collector_version = EXCLUDED.collector_version,
		source_version = EXCLUDED.source_version, plan = EXCLUDED.plan, ingested_at = now()`,
		e.EventID, orgID, e.Source, e.Tool, e.Origin, e.Granularity, e.OccurredAt, nullable(e.SessionID),
		nullable(r.deviceID), r.actorID, e.Repo, e.Model, e.Provider,
		e.Tokens.Input, e.Tokens.Output, e.Tokens.CacheRead, e.Tokens.CacheWrite, e.Tokens.CacheWrite1h, e.Tokens.Reasoning, e.Requests,
		numeric(e.CostReportedUSD), numeric(r.estimated), nullable(r.pricing), e.BillingMode,
		nullable(e.CollectorVersion), nullable(e.SourceVersion), e.Plan)
}

// numeric renders a cost for a numeric(14,6) parameter.
func numeric(m *event.Money) *string {
	if m == nil {
		return nil
	}
	s := microToNumeric(int64(*m))
	return &s
}

func microToNumeric(v int64) string {
	sign := ""
	if v < 0 {
		sign, v = "-", -v
	}
	return sign + strconv.FormatInt(v/1_000_000, 10) + "." + fmt.Sprintf("%06d", v%1_000_000)
}

// --- rollup deltas ---

type dailyKey struct {
	day, source, tool, origin, actor, repo, model, billing string
}

type dailyVals struct {
	input, output, cacheRead, cacheWrite, cacheWrite1h, reasoning, requests, events int64
	reported, estimated                                                             int64 // micro-dollars
	estimatedEvents, unpricedEvents                                                 int64
}

type sessionKey struct{ source, session string }

type sessionVals struct {
	tool, actor, repo    string
	first, last          time.Time
	models               []string
	events, tokens, cost int64 // cost in micro-dollars: reported, else estimated
	added                bool  // some event was added (not only removed)
}

// planKey is one plan_usage row: an actor's events on a plan in a month (D44).
type planKey struct{ month, actor, tool, plan, billing string }

type deltas struct {
	daily    map[dailyKey]*dailyVals
	sessions map[sessionKey]*sessionVals
	plans    map[planKey]int64
}

func newDeltas() *deltas {
	return &deltas{daily: map[dailyKey]*dailyVals{}, sessions: map[sessionKey]*sessionVals{}, plans: map[planKey]int64{}}
}

// add records a row's contribution to the rollups, with sign +1 (added) or -1 (removed).
func (d *deltas) add(r row, sign int64, loc *time.Location) {
	e := r.ev
	local := e.OccurredAt.In(loc)
	k := dailyKey{local.Format(time.DateOnly), string(e.Source), string(e.Tool), string(e.Origin),
		r.actorID, e.Repo, e.Model, string(e.BillingMode)}
	if e.Plan != "" && (e.BillingMode == event.BillingSubscription || e.BillingMode == event.BillingSeat) {
		month := time.Date(local.Year(), local.Month(), 1, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
		d.plans[planKey{month, r.actorID, string(e.Tool), e.Plan, string(e.BillingMode)}] += sign
	}
	v := d.daily[k]
	if v == nil {
		v = &dailyVals{}
		d.daily[k] = v
	}
	t := e.Tokens
	v.input += sign * t.Input
	v.output += sign * t.Output
	v.cacheRead += sign * t.CacheRead
	v.cacheWrite += sign * t.CacheWrite
	v.cacheWrite1h += sign * t.CacheWrite1h
	v.reasoning += sign * t.Reasoning
	v.requests += sign * e.Requests
	v.events += sign
	var cost int64
	switch {
	case e.CostReportedUSD != nil:
		v.reported += sign * int64(*e.CostReportedUSD)
		cost = int64(*e.CostReportedUSD)
	case r.estimated != nil:
		v.estimated += sign * int64(*r.estimated)
		v.estimatedEvents += sign
		cost = int64(*r.estimated)
	default:
		v.unpricedEvents += sign
	}

	if e.SessionID == "" {
		return
	}
	sk := sessionKey{string(e.Source), e.SessionID}
	sv := d.sessions[sk]
	if sv == nil {
		sv = &sessionVals{tool: string(e.Tool), actor: r.actorID, repo: e.Repo, first: e.OccurredAt, last: e.OccurredAt}
		d.sessions[sk] = sv
	}
	sv.events += sign
	sv.tokens += sign * (t.Input + t.Output + t.CacheRead + t.CacheWrite)
	sv.cost += sign * cost
	if sign > 0 {
		if !sv.added {
			sv.tool, sv.actor, sv.repo, sv.first, sv.last = string(e.Tool), r.actorID, e.Repo, e.OccurredAt, e.OccurredAt
		}
		sv.added = true
		if e.OccurredAt.Before(sv.first) {
			sv.first = e.OccurredAt
		}
		if e.OccurredAt.After(sv.last) {
			sv.last = e.OccurredAt
		}
		if e.Model != "" && !slices.Contains(sv.models, e.Model) {
			sv.models = append(sv.models, e.Model)
		}
	}
}

// queue adds the rollup writes to the batch, then removes rows left with no events.
func (d *deltas) queue(b *pgx.Batch, orgID string) {
	for k, v := range d.daily {
		if *v == (dailyVals{}) {
			continue
		}
		b.Queue(`INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cache_write_1h_tokens, reasoning_tokens,
			requests, event_count, cost_reported_usd, cost_estimated_usd, estimated_event_count, unpriced_event_count)
			VALUES ($1, $2::date, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17,
			$18::numeric, $19::numeric, $20, $21)
			ON CONFLICT (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode) DO UPDATE SET
			input_tokens = usage_daily.input_tokens + EXCLUDED.input_tokens,
			output_tokens = usage_daily.output_tokens + EXCLUDED.output_tokens,
			cache_read_tokens = usage_daily.cache_read_tokens + EXCLUDED.cache_read_tokens,
			cache_write_tokens = usage_daily.cache_write_tokens + EXCLUDED.cache_write_tokens,
			cache_write_1h_tokens = usage_daily.cache_write_1h_tokens + EXCLUDED.cache_write_1h_tokens,
			reasoning_tokens = usage_daily.reasoning_tokens + EXCLUDED.reasoning_tokens,
			requests = usage_daily.requests + EXCLUDED.requests,
			event_count = usage_daily.event_count + EXCLUDED.event_count,
			cost_reported_usd = usage_daily.cost_reported_usd + EXCLUDED.cost_reported_usd,
			cost_estimated_usd = usage_daily.cost_estimated_usd + EXCLUDED.cost_estimated_usd,
			estimated_event_count = usage_daily.estimated_event_count + EXCLUDED.estimated_event_count,
			unpriced_event_count = usage_daily.unpriced_event_count + EXCLUDED.unpriced_event_count`,
			orgID, k.day, k.source, k.tool, k.origin, k.actor, k.repo, k.model, k.billing,
			v.input, v.output, v.cacheRead, v.cacheWrite, v.cacheWrite1h, v.reasoning, v.requests, v.events,
			microToNumeric(v.reported), microToNumeric(v.estimated), v.estimatedEvents, v.unpricedEvents)
		if v.events <= 0 { // a key can be emptied, or touched and emptied within one batch
			b.Queue(`DELETE FROM usage_daily WHERE org_id = $1 AND day = $2::date AND source = $3 AND tool = $4 AND origin = $5
				AND actor_id = $6 AND repo = $7 AND model = $8 AND billing_mode = $9 AND event_count = 0`,
				orgID, k.day, k.source, k.tool, k.origin, k.actor, k.repo, k.model, k.billing)
		}
	}
	for k, n := range d.plans {
		if n == 0 {
			continue
		}
		b.Queue(`INSERT INTO plan_usage (org_id, month, actor_id, tool, plan, billing_mode, event_count)
			VALUES ($1, $2::date, $3, $4, $5, $6, $7)
			ON CONFLICT (org_id, month, actor_id, tool, plan, billing_mode) DO UPDATE SET
			event_count = plan_usage.event_count + EXCLUDED.event_count`,
			orgID, k.month, k.actor, k.tool, k.plan, k.billing, n)
		if n < 0 {
			b.Queue(`DELETE FROM plan_usage WHERE org_id = $1 AND month = $2::date AND actor_id = $3 AND tool = $4
				AND plan = $5 AND billing_mode = $6 AND event_count <= 0`, orgID, k.month, k.actor, k.tool, k.plan, k.billing)
		}
	}
	for k, v := range d.sessions {
		if v.events == 0 && v.tokens == 0 && v.cost == 0 && len(v.models) == 0 {
			continue
		}
		models := v.models
		if models == nil {
			models = []string{}
		}
		b.Queue(`INSERT INTO sessions (org_id, source, session_id, tool, actor_id, repo, first_seen_at, last_seen_at,
			models, event_count, total_tokens, cost_usd)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12::numeric)
			ON CONFLICT (org_id, source, session_id) DO UPDATE SET
			first_seen_at = LEAST(sessions.first_seen_at, EXCLUDED.first_seen_at),
			last_seen_at = GREATEST(sessions.last_seen_at, EXCLUDED.last_seen_at),
			models = ARRAY(SELECT DISTINCT m FROM unnest(sessions.models || EXCLUDED.models) AS m ORDER BY m),
			event_count = sessions.event_count + EXCLUDED.event_count,
			total_tokens = sessions.total_tokens + EXCLUDED.total_tokens,
			cost_usd = sessions.cost_usd + EXCLUDED.cost_usd`,
			orgID, k.source, k.session, v.tool, v.actor, v.repo, v.first, v.last,
			models, v.events, v.tokens, microToNumeric(v.cost))
		if v.events <= 0 { // e.g. a fork copy added, then moved to its original session, in one batch
			b.Queue(`DELETE FROM sessions WHERE org_id = $1 AND source = $2 AND session_id = $3 AND event_count <= 0`,
				orgID, k.source, k.session)
		}
	}
}

// IngestImported stores events built by a vendor API importer (D15). Each
// event's actor is resolved from the vendor's identifiers, in order: email,
// vendor user, API key, else the source's catch-all "unknown:<source>"
// actor (DATA_MODEL §2). A new email actor is linked to the person with the
// same primary email, ignoring case (D13). Invalid events are skipped and
// counted in Rejected. A stored event is replaced by the new copy, so a
// vendor's corrections flow into the rollups.
func (s *Store) IngestImported(ctx context.Context, events []event.ImportedEvent) (IngestResult, error) {
	valid := make([]event.ImportedEvent, 0, len(events))
	rejected := 0
	cutoff := s.RetentionCutoff()
	for _, e := range events {
		if err := e.Validate(); err != nil {
			rejected++
			continue
		}
		// older than the raw events kept: it may have been counted already (D65)
		if !cutoff.IsZero() && e.OccurredAt.Before(cutoff) {
			rejected++
			continue
		}
		valid = append(valid, e)
	}
	res, err := s.ingest(ctx, len(valid), true, func(ctx context.Context, tx pgx.Tx) ([]row, error) {
		cache := map[[2]string]string{}
		rows := make([]row, len(valid))
		for i, e := range valid {
			kind, value := importedActor(e)
			key := [2]string{kind, value}
			actorID, ok := cache[key]
			if !ok {
				var err error
				if actorID, err = s.ensureActor(ctx, tx, kind, value); err != nil {
					return nil, err
				}
				cache[key] = actorID
			}
			rows[i] = row{ev: e.UsageEvent, actorID: actorID}
		}
		return rows, nil
	})
	res.Rejected = rejected
	return res, err
}

// importedActor picks the actor kind and value for an imported event.
func importedActor(e event.ImportedEvent) (kind, value string) {
	a := e.Actor
	switch {
	case a.Email != "":
		return "email", a.Email
	case a.ExternalID != "" && a.Kind == event.ActorVendorUser:
		return "vendor_user", string(e.Source) + ":" + a.ExternalID
	case a.ExternalID != "" && a.Kind == event.ActorAPIKey:
		return "api_key", string(e.Source) + ":" + a.ExternalID
	}
	return "unknown", "unknown:" + string(e.Source)
}

// ensureActor returns the id of an actor, creating it if needed. A new email
// actor is linked to the person whose primary email matches, ignoring case;
// an existing actor's person is never changed (an admin's mapping wins).
func (s *Store) ensureActor(ctx context.Context, tx pgx.Tx, kind, value string) (string, error) {
	var actorID string
	err := tx.QueryRow(ctx, `
		WITH ins AS (
			INSERT INTO actors (id, org_id, kind, value, person_id)
			VALUES ($1, $2, $3, $4,
				CASE WHEN $3 = 'email' THEN (SELECT p.id FROM people p WHERE p.org_id = $2 AND lower(p.primary_email) = lower($4) LIMIT 1) END)
			ON CONFLICT (org_id, kind, value) DO NOTHING
			RETURNING id::text)
		SELECT id FROM ins
		UNION ALL
		SELECT id::text FROM actors WHERE org_id = $2 AND kind = $3 AND value = $4
		LIMIT 1`, id.New(), s.orgID, kind, value).Scan(&actorID)
	if err != nil {
		return "", fmt.Errorf("resolve actor: %w", err)
	}
	return actorID, nil
}
