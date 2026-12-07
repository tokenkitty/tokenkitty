package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// MyDataStore serves a user's own stored data (M4.4, D62).
type MyDataStore interface {
	MyData(ctx context.Context, personID string, recent int) (store.MyData, error)
}

const myRecentEvents = 20

type identityJSON struct {
	Kind        string  `json:"kind"`
	Value       string  `json:"value"`
	DeviceOS    *string `json:"device_os"`
	FirstSeenAt string  `json:"first_seen_at"`
	LastUsedOn  *string `json:"last_used_on"`
}

// storedEventJSON names every usage_events column as it is stored.
type storedEventJSON struct {
	EventID            string  `json:"event_id"`
	Source             string  `json:"source"`
	Tool               string  `json:"tool"`
	Origin             string  `json:"origin"`
	Granularity        string  `json:"granularity"`
	OccurredAt         string  `json:"occurred_at"`
	SessionID          *string `json:"session_id"`
	Repo               string  `json:"repo"`
	Model              string  `json:"model"`
	Provider           string  `json:"provider"`
	Actor              string  `json:"actor"` // "<kind> <value>": who the event is attributed to
	InputTokens        int64   `json:"input_tokens"`
	OutputTokens       int64   `json:"output_tokens"`
	CacheReadTokens    int64   `json:"cache_read_tokens"`
	CacheWriteTokens   int64   `json:"cache_write_tokens"`
	CacheWrite1hTokens int64   `json:"cache_write_1h_tokens"`
	ReasoningTokens    int64   `json:"reasoning_tokens"`
	Requests           int64   `json:"requests"`
	CostReportedUSD    *string `json:"cost_reported_usd"`
	CostEstimatedUSD   *string `json:"cost_estimated_usd"`
	PricingVersion     *string `json:"pricing_version"`
	BillingMode        string  `json:"billing_mode"`
	Plan               *string `json:"plan"`
	CollectorVersion   *string `json:"collector_version"`
	SourceVersion      *string `json:"source_version"`
	IngestedAt         string  `json:"ingested_at"`
}

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// myDataHandler serves GET /api/v1/me/data: what is stored about the signed-in
// user's own person. Never anyone else's: the person comes from the session.
func myDataHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u := userFrom(r.Context())
		if u.PersonID == "" {
			writeJSON(w, http.StatusOK, map[string]any{"linked": false})
			return
		}
		d, err := o.MyData.MyData(r.Context(), u.PersonID, myRecentEvents)
		if errors.Is(err, store.ErrNotFound) {
			writeJSON(w, http.StatusOK, map[string]any{"linked": false})
			return
		}
		if err != nil {
			o.Logger.Error("my data failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "could not load your data")
			return
		}
		ids := make([]identityJSON, 0, len(d.Actors))
		for _, a := range d.Actors {
			ids = append(ids, identityJSON{Kind: a.Kind, Value: a.Value, DeviceOS: orNil(a.DeviceOS), FirstSeenAt: stamp(a.FirstSeenAt), LastUsedOn: orNil(a.LastUsedOn)})
		}
		events := make([]storedEventJSON, 0, len(d.Recent))
		for _, e := range d.Recent {
			events = append(events, storedEventJSON{
				EventID: e.EventID, Source: e.Source, Tool: e.Tool, Origin: e.Origin, Granularity: e.Granularity, OccurredAt: stamp(e.OccurredAt),
				SessionID: orNil(e.SessionID), Repo: e.Repo, Model: e.Model, Provider: e.Provider, Actor: e.ActorKind + " " + e.ActorValue,
				InputTokens: e.InputTokens, OutputTokens: e.OutputTokens, CacheReadTokens: e.CacheReadTokens, CacheWriteTokens: e.CacheWriteTokens,
				CacheWrite1hTokens: e.CacheWrite1hTokens, ReasoningTokens: e.ReasoningTokens, Requests: e.Requests,
				CostReportedUSD: e.CostReportedUSD, CostEstimatedUSD: e.CostEstimatedUSD, PricingVersion: orNil(e.PricingVersion),
				BillingMode: e.BillingMode, Plan: orNil(e.Plan), CollectorVersion: orNil(e.CollectorVersion), SourceVersion: orNil(e.SourceVersion),
				IngestedAt: stamp(e.IngestedAt),
			})
		}
		summary := map[string]any{"count": d.Events, "first_at": nil, "last_at": nil}
		if d.FirstEvent != nil {
			summary["first_at"], summary["last_at"] = stamp(*d.FirstEvent), stamp(*d.LastEvent)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"linked":        true,
			"person":        map[string]any{"display_name": d.DisplayName, "primary_email": orNil(d.PrimaryEmail), "team": orNil(d.TeamName)},
			"identities":    ids,
			"events":        summary,
			"recent_events": events,
		})
	}
}
