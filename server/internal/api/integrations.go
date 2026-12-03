package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/importers"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// IntegrationService configures and runs vendor API importers (M3.1).
type IntegrationService interface {
	List(ctx context.Context) ([]importers.Status, error)
	Configure(ctx context.Context, by, name string, enabled *bool, creds importers.Credentials) (importers.Status, error)
	Remove(ctx context.Context, by, name string) error
	Test(ctx context.Context, name string, creds importers.Credentials) error
	RunNow(ctx context.Context, name string) (importers.Result, error)
	CanStoreCredentials() bool
}

type fieldJSON struct {
	Name     string `json:"name"`
	Label    string `json:"label"`
	Secret   bool   `json:"secret"`
	Required bool   `json:"required"`
	Help     string `json:"help,omitempty"`
}

type integrationJSON struct {
	Name           string      `json:"name"`
	Label          string      `json:"label"`
	Fields         []fieldJSON `json:"fields"`
	Configured     bool        `json:"configured"`
	CredentialsSet []string    `json:"credentials_set"`
	Enabled        bool        `json:"enabled"`
	ImportedUntil  *string     `json:"imported_until"`
	LastRunAt      *string     `json:"last_run_at"`
	LastSuccessAt  *string     `json:"last_success_at"`
	LastError      *string     `json:"last_error"`
	LastImported   int         `json:"last_imported"`
	Running        bool        `json:"running"`
}

func timeJSON(t *time.Time) *string {
	if t == nil {
		return nil
	}
	s := t.UTC().Format(time.RFC3339)
	return &s
}

func toIntegrationJSON(s importers.Status) integrationJSON {
	fields := make([]fieldJSON, 0, len(s.Fields))
	for _, f := range s.Fields {
		fields = append(fields, fieldJSON{Name: f.Name, Label: f.Label, Secret: f.Secret, Required: f.Required, Help: f.Help})
	}
	set := s.CredentialsSet
	if set == nil {
		set = []string{}
	}
	return integrationJSON{
		Name: s.Name, Label: s.Label, Fields: fields, Configured: s.Configured, CredentialsSet: set, Enabled: s.Enabled,
		ImportedUntil: timeJSON(s.Run.Cursor), LastRunAt: timeJSON(s.Run.LastRunAt), LastSuccessAt: timeJSON(s.Run.LastSuccessAt),
		LastError: orNil(s.Run.LastError), LastImported: s.Run.LastImported, Running: s.Run.RunningSince != nil,
	}
}

func integrationFailed(o Options, w http.ResponseWriter, err error) {
	var fe *importers.FieldError
	switch {
	case errors.As(err, &fe):
		writeFieldError(w, "credentials."+fe.Field, fe.Problem)
	case errors.Is(err, importers.ErrUnknown):
		writeError(w, http.StatusNotFound, "not_found", "no such integration")
	case errors.Is(err, importers.ErrNoSecretKey):
		writeError(w, http.StatusConflict, "no_secret_key", err.Error())
	case errors.Is(err, importers.ErrNotConfigured):
		writeError(w, http.StatusConflict, "not_configured", err.Error())
	case errors.Is(err, importers.ErrBusy):
		writeError(w, http.StatusConflict, "busy", err.Error())
	default:
		o.Logger.Error("integration request failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "the integration request failed")
	}
}

func mountIntegrations(mux *http.ServeMux, o Options) {
	admin := func(h http.HandlerFunc) http.HandlerFunc { return requireUser(o, h, store.RoleAdmin) }

	mux.HandleFunc("GET /api/v1/integrations", admin(func(w http.ResponseWriter, r *http.Request) {
		list, err := o.Integrations.List(r.Context())
		if err != nil {
			integrationFailed(o, w, err)
			return
		}
		out := make([]integrationJSON, 0, len(list))
		for _, s := range list {
			out = append(out, toIntegrationJSON(s))
		}
		writeJSON(w, http.StatusOK, map[string]any{"integrations": out, "secret_key_set": o.Integrations.CanStoreCredentials()})
	}))

	// PUT {"enabled": true, "credentials": {"api_key": "..."}}: both optional;
	// given credential fields replace the stored ones, others are kept.
	mux.HandleFunc("PUT /api/v1/integrations/{name}", admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Enabled     *bool             `json:"enabled"`
			Credentials map[string]string `json:"credentials"`
		}
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		st, err := o.Integrations.Configure(r.Context(), userFrom(r.Context()).ID, r.PathValue("name"), req.Enabled, req.Credentials)
		if err != nil {
			integrationFailed(o, w, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"integration": toIntegrationJSON(st)})
	}))

	mux.HandleFunc("DELETE /api/v1/integrations/{name}", admin(func(w http.ResponseWriter, r *http.Request) {
		if err := o.Integrations.Remove(r.Context(), userFrom(r.Context()).ID, r.PathValue("name")); err != nil {
			integrationFailed(o, w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	// POST {"credentials": {...}} (optional): checks the given credentials,
	// filled in with the stored ones. A rejected key is a normal answer, not an error.
	mux.HandleFunc("POST /api/v1/integrations/{name}/test", admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Credentials map[string]string `json:"credentials"`
		}
		if r.ContentLength != 0 && !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		err := o.Integrations.Test(ctx, r.PathValue("name"), req.Credentials)
		var fe *importers.FieldError
		switch {
		case err == nil:
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		case errors.As(err, &fe) || errors.Is(err, importers.ErrUnknown) || errors.Is(err, importers.ErrNoSecretKey):
			integrationFailed(o, w, err)
		default:
			writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": err.Error()})
		}
	}))

	mux.HandleFunc("POST /api/v1/integrations/{name}/run", admin(func(w http.ResponseWriter, r *http.Request) {
		res, err := o.Integrations.RunNow(r.Context(), r.PathValue("name"))
		if err != nil && res.To.IsZero() {
			integrationFailed(o, w, err)
			return
		}
		out := map[string]any{
			"from": res.From.UTC().Format(time.RFC3339), "to": res.To.UTC().Format(time.RFC3339), "fetched": res.Fetched,
			"accepted": res.Ingest.Accepted, "duplicates": res.Ingest.Duplicates, "rejected": res.Ingest.Rejected,
		}
		if err != nil {
			// the vendor or the import failed after the run started; it is recorded as the last error
			out["error"] = err.Error()
			writeJSON(w, http.StatusBadGateway, out)
			return
		}
		writeJSON(w, http.StatusOK, out)
	}))
}
