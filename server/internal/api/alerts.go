package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// AlertStore is what the alert endpoints need (M4.1, D57).
type AlertStore interface {
	ListAlerts(ctx context.Context, limit int) ([]store.Alert, error)
	GetRunawayRule(ctx context.Context) (store.RunawayRule, error)
	SetRunawayRule(ctx context.Context, by string, r store.RunawayRule) (store.RunawayRule, error)
}

type alertJSON struct {
	ID        string         `json:"id"`
	Kind      string         `json:"kind"`
	RefID     string         `json:"ref_id"`
	PeriodKey string         `json:"period_key"`
	Threshold int            `json:"threshold"`
	Title     string         `json:"title"`
	Text      string         `json:"text"`
	Data      map[string]any `json:"data"`
	Status    string         `json:"status"`
	Attempts  int            `json:"attempts"`
	LastError *string        `json:"last_error"`
	CreatedAt string         `json:"created_at"`
	SentAt    *string        `json:"sent_at"`
}

func toAlertJSON(a store.Alert) alertJSON {
	out := alertJSON{ID: a.ID, Kind: a.Kind, RefID: a.RefID, PeriodKey: a.PeriodKey, Threshold: a.Threshold, Title: a.Title, Text: a.Text,
		Data: a.Data, Status: a.Status, Attempts: a.Attempts, LastError: orNil(a.LastError), CreatedAt: a.CreatedAt.UTC().Format(time.RFC3339)}
	if out.Data == nil {
		out.Data = map[string]any{}
	}
	if a.SentAt != nil {
		s := a.SentAt.UTC().Format(time.RFC3339)
		out.SentAt = &s
	}
	return out
}

type runawayJSON struct {
	MaxSessionUSD    *string  `json:"max_session_usd"`
	MaxTokensPerHour *int64   `json:"max_tokens_per_hour"`
	Channels         []string `json:"channels"`
	UpdatedAt        *string  `json:"updated_at"`
}

func toRunawayJSON(r store.RunawayRule) runawayJSON {
	out := runawayJSON{MaxSessionUSD: orNil(r.MaxSessionUSD), Channels: r.Channels}
	if r.MaxTokensPerHour > 0 {
		v := r.MaxTokensPerHour
		out.MaxTokensPerHour = &v
	}
	if out.Channels == nil {
		out.Channels = []string{}
	}
	if r.UpdatedAt != nil {
		s := r.UpdatedAt.UTC().Format(time.RFC3339)
		out.UpdatedAt = &s
	}
	return out
}

// runawayRequest replaces the rule; a missing or null limit is off.
type runawayRequest struct {
	MaxSessionUSD    *json.Number `json:"max_session_usd"`
	MaxTokensPerHour *int64       `json:"max_tokens_per_hour"`
	Channels         []string     `json:"channels"`
}

const maxTokensPerHour = 1_000_000_000_000

func runawayInput(req runawayRequest) (r store.RunawayRule, field, problem string) {
	if req.MaxSessionUSD != nil {
		amount, ok := money2(string(*req.MaxSessionUSD))
		if !ok {
			return r, "max_session_usd", "must be more than 0, with at most 2 decimals"
		}
		r.MaxSessionUSD = amount
	}
	if req.MaxTokensPerHour != nil {
		if *req.MaxTokensPerHour <= 0 || *req.MaxTokensPerHour > maxTokensPerHour {
			return r, "max_tokens_per_hour", "must be a whole number from 1 to 1,000,000,000,000"
		}
		r.MaxTokensPerHour = *req.MaxTokensPerHour
	}
	if len(req.Channels) > maxChannels {
		return r, "channels", "at most 20"
	}
	for _, id := range req.Channels {
		if !uuidRe.MatchString(id) {
			return r, "channels", "must be channel ids"
		}
	}
	r.Channels = append([]string{}, req.Channels...)
	return r, "", ""
}

func mountAlerts(mux *http.ServeMux, o Options) {
	admin := func(h http.HandlerFunc) http.HandlerFunc { return requireUser(o, h, store.RoleAdmin) }
	reader := func(h http.HandlerFunc) http.HandlerFunc { return requireUser(o, h, store.RoleAdmin, store.RoleViewer) }
	failed := func(w http.ResponseWriter, err error) {
		if errors.Is(err, store.ErrNoChannel) {
			writeFieldError(w, "channels", "no such notification channel")
			return
		}
		o.Logger.Error("alert request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "the alert request failed")
	}

	// GET /alerts?limit=100: the alert history, newest first.
	mux.HandleFunc("GET /api/v1/alerts", reader(func(w http.ResponseWriter, r *http.Request) {
		limit := 100
		if v := r.URL.Query().Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 500 {
				writeFieldError(w, "limit", "must be from 1 to 500")
				return
			}
			limit = n
		}
		list, err := o.Alerts.ListAlerts(r.Context(), limit)
		if err != nil {
			failed(w, err)
			return
		}
		out := make([]alertJSON, 0, len(list))
		for _, a := range list {
			out = append(out, toAlertJSON(a))
		}
		writeJSON(w, http.StatusOK, map[string]any{"alerts": out})
	}))
	mux.HandleFunc("GET /api/v1/alerts/runaway", reader(func(w http.ResponseWriter, r *http.Request) {
		rule, err := o.Alerts.GetRunawayRule(r.Context())
		if err != nil {
			failed(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"rule": toRunawayJSON(rule)})
	}))
	mux.HandleFunc("PUT /api/v1/alerts/runaway", admin(func(w http.ResponseWriter, r *http.Request) {
		var req runawayRequest
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		in, field, problem := runawayInput(req)
		if field != "" {
			writeFieldError(w, field, problem)
			return
		}
		rule, err := o.Alerts.SetRunawayRule(r.Context(), userFrom(r.Context()).ID, in)
		if err != nil {
			failed(w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"rule": toRunawayJSON(rule)})
	}))
}
