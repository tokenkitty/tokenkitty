package api

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// AuditStore serves the audit log (M5.2, D65).
type AuditStore interface {
	ListAudit(ctx context.Context, limit int, before int64) ([]store.AuditEntry, error)
}

type auditJSON struct {
	ID   int64   `json:"id"`
	At   string  `json:"at"`
	User *string `json:"user"` // null: the server's command line or first start, or nobody signed in
	// UserDeleted: a user did it whose account has since been deleted (user is null)
	UserDeleted bool           `json:"user_deleted"`
	Action      string         `json:"action"`
	Details     map[string]any `json:"details"`
}

// auditHandler serves GET /api/v1/audit?limit=100&before=<id>: changes and
// security events, newest first. next_before pages back.
func auditHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		limit := 100
		if v := q.Get("limit"); v != "" {
			n, err := strconv.Atoi(v)
			if err != nil || n < 1 || n > 500 {
				writeFieldError(w, "limit", "must be from 1 to 500")
				return
			}
			limit = n
		}
		var before int64
		if v := q.Get("before"); v != "" {
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil || n < 1 {
				writeFieldError(w, "before", "must be an entry id")
				return
			}
			before = n
		}
		list, err := o.Audit.ListAudit(r.Context(), limit, before)
		if err != nil {
			o.Logger.Error("audit log failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "could not load the audit log")
			return
		}
		out := make([]auditJSON, 0, len(list))
		for _, e := range list {
			out = append(out, auditJSON{ID: e.ID, At: e.At.UTC().Format(time.RFC3339), User: orNil(e.UserEmail), UserDeleted: e.UserDeleted, Action: e.Action, Details: e.Details})
		}
		body := map[string]any{"entries": out, "next_before": nil}
		if len(list) == limit {
			body["next_before"] = list[len(list)-1].ID
		}
		writeJSON(w, http.StatusOK, body)
	}
}
