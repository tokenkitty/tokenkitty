package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/notify"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// ChannelService manages where alerts go (M4.1, D56).
type ChannelService interface {
	List(ctx context.Context) ([]store.Channel, error)
	Create(ctx context.Context, by, kind, name string, t notify.Target) (store.Channel, error)
	Update(ctx context.Context, by, channelID string, name *string, t *notify.Target) (store.Channel, error)
	Delete(ctx context.Context, by, channelID string) error
	Test(ctx context.Context, channelID string) error
	CanStore() bool
	EmailEnabled() bool
}

type channelJSON struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Hint      string `json:"hint"`
	CreatedAt string `json:"created_at"`
}

func toChannelJSON(c store.Channel) channelJSON {
	return channelJSON{ID: c.ID, Kind: c.Kind, Name: c.Name, Hint: c.Hint, CreatedAt: c.CreatedAt.UTC().Format(time.RFC3339)}
}

// channelRequest: url (slack, webhook), secret (webhook, optional), to (email).
// On PATCH, sending any of url, secret or to replaces the whole target.
type channelRequest struct {
	Kind   string    `json:"kind"`
	Name   optString `json:"name"`
	URL    optString `json:"url"`
	Secret optString `json:"secret"`
	To     optString `json:"to"`
}

func (r channelRequest) target() *notify.Target {
	if !r.URL.set && !r.Secret.set && !r.To.set {
		return nil
	}
	return &notify.Target{URL: r.URL.value, Secret: r.Secret.value, To: r.To.value}
}

func channelFailed(o Options, w http.ResponseWriter, err error) {
	var fe *notify.FieldError
	switch {
	case errors.As(err, &fe):
		writeFieldError(w, fe.Field, fe.Problem)
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such channel")
	case errors.Is(err, notify.ErrNoSecretKey):
		writeError(w, http.StatusConflict, "no_secret_key", err.Error())
	case errors.Is(err, notify.ErrNoSMTP):
		writeError(w, http.StatusConflict, "no_smtp", err.Error())
	default:
		o.Logger.Error("channel request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "the channel request failed")
	}
}

func mountChannels(mux *http.ServeMux, o Options) {
	admin := func(h http.HandlerFunc) http.HandlerFunc { return requireUser(o, h, store.RoleAdmin) }
	by := func(r *http.Request) string { return userFrom(r.Context()).ID }

	mux.HandleFunc("GET /api/v1/channels", admin(func(w http.ResponseWriter, r *http.Request) {
		list, err := o.Channels.List(r.Context())
		if err != nil {
			channelFailed(o, w, err)
			return
		}
		out := make([]channelJSON, 0, len(list))
		for _, c := range list {
			out = append(out, toChannelJSON(c))
		}
		writeJSON(w, http.StatusOK, map[string]any{"channels": out, "secret_key_set": o.Channels.CanStore(), "email_enabled": o.Channels.EmailEnabled()})
	}))
	mux.HandleFunc("POST /api/v1/channels", admin(func(w http.ResponseWriter, r *http.Request) {
		var req channelRequest
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		t := req.target()
		if t == nil {
			t = &notify.Target{}
		}
		c, err := o.Channels.Create(r.Context(), by(r), req.Kind, req.Name.value, *t)
		if err != nil {
			channelFailed(o, w, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"channel": toChannelJSON(c)})
	}))
	mux.HandleFunc("PATCH /api/v1/channels/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		channelID, ok := pathID(w, r)
		if !ok {
			return
		}
		var req channelRequest
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		if req.Kind != "" {
			writeFieldError(w, "kind", "cannot change; create a new channel instead")
			return
		}
		c, err := o.Channels.Update(r.Context(), by(r), channelID, req.Name.ptr(), req.target())
		if err != nil {
			channelFailed(o, w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"channel": toChannelJSON(c)})
	}))
	mux.HandleFunc("DELETE /api/v1/channels/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		channelID, ok := pathID(w, r)
		if !ok {
			return
		}
		if err := o.Channels.Delete(r.Context(), by(r), channelID); err != nil {
			channelFailed(o, w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	// POST /channels/{id}/test sends a test message; a delivery failure is a normal answer.
	mux.HandleFunc("POST /api/v1/channels/{id}/test", admin(func(w http.ResponseWriter, r *http.Request) {
		channelID, ok := pathID(w, r)
		if !ok {
			return
		}
		err := o.Channels.Test(r.Context(), channelID)
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		case errors.Is(err, store.ErrNotFound), errors.Is(err, notify.ErrNoSecretKey), errors.Is(err, notify.ErrNoSMTP):
			channelFailed(o, w, err)
		default:
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		}
	}))
}
