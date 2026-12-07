package api

import (
	"fmt"
	"net/http"
	"strconv"
	"time"
)

type sessionJSON struct {
	Source       string   `json:"source"`
	SessionID    string   `json:"session_id"`
	Tool         string   `json:"tool"`
	Repo         string   `json:"repo"`
	PersonKey    string   `json:"person_key"`
	Person       string   `json:"person"`
	Models       []string `json:"models"`
	StartedAt    string   `json:"started_at"`
	LastSeenAt   string   `json:"last_seen_at"`
	DurationSecs int64    `json:"duration_seconds"`
	Events       int64    `json:"events"`
	Tokens       int64    `json:"tokens"`
	// before reconciliation with vendor billing: for ranking, never for totals (D16)
	CostUSD string `json:"cost_before_reconciliation_usd"`
}

// sessionsHandler serves GET /api/v1/sessions?limit=50: the most expensive
// sessions overlapping the range, metadata only. Their costs are not added up
// anywhere (D16).
func sessionsHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		limit := defaultLimit
		if v := r.URL.Query().Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > maxLimit {
				writeFieldError(w, "limit", fmt.Sprintf("must be a number from 1 to %d", maxLimit))
				return
			}
			limit = n
		}
		rep, ok := parseReport(o, w, r)
		if !ok {
			return
		}
		list, err := o.Reports.TopSessions(r.Context(), rep.filter, limit)
		if err != nil {
			reportFailed(o, w, err)
			return
		}
		out := make([]sessionJSON, 0, len(list))
		for _, s := range list {
			out = append(out, sessionJSON{
				Source: s.Source, SessionID: s.SessionID, Tool: s.Tool, Repo: s.Repo, PersonKey: s.PersonKey, Person: s.Person, Models: s.Models,
				StartedAt: s.FirstSeen.UTC().Format(time.RFC3339), LastSeenAt: s.LastSeen.UTC().Format(time.RFC3339),
				DurationSecs: int64(s.LastSeen.Sub(s.FirstSeen).Seconds()), Events: s.Events, Tokens: s.Tokens, CostUSD: s.CostUSD,
			})
		}
		body := rep.rangeJSON()
		body["sessions"] = out
		writeJSON(w, http.StatusOK, body)
	}
}
