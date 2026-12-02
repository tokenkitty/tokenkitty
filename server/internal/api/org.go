package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// OrgStore reads the organization and changes its reporting time zone (D12).
type OrgStore interface {
	OrgInfo(ctx context.Context) (store.OrgInfo, error)
	SetReportingTZ(ctx context.Context, by, tz string) (store.TZChange, error)
}

type orgJSON struct {
	Name              string  `json:"name"`
	ReportingTZ       string  `json:"reporting_tz"`
	RollupRebuiltFrom *string `json:"rollup_rebuilt_from"`
}

func toOrgJSON(o store.OrgInfo) orgJSON {
	out := orgJSON{Name: o.Name, ReportingTZ: o.ReportingTZ}
	if o.RollupRebuiltFrom != nil {
		d := o.RollupRebuiltFrom.Format(time.DateOnly)
		out.RollupRebuiltFrom = &d
	}
	return out
}

func mountOrg(mux *http.ServeMux, o Options) {
	admin := func(h http.HandlerFunc) http.HandlerFunc { return requireUser(o, h, store.RoleAdmin) }

	mux.HandleFunc("GET /api/v1/org", admin(func(w http.ResponseWriter, r *http.Request) {
		org, err := o.Org.OrgInfo(r.Context())
		if err != nil {
			o.Logger.Error("load org failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "could not load the organization")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"org": toOrgJSON(org)})
	}))

	// PATCH /api/v1/org {"reporting_tz": "Europe/Berlin"} changes the time zone
	// and rebuilds the daily rollups from the raw events still kept, before it
	// answers. Days before rollup_rebuilt_from keep their old boundaries.
	mux.HandleFunc("PATCH /api/v1/org", admin(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ReportingTZ optString `json:"reporting_tz"`
		}
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		if !req.ReportingTZ.set {
			writeFieldError(w, "reporting_tz", "is required")
			return
		}
		res, err := o.Org.SetReportingTZ(r.Context(), userFrom(r.Context()).ID, req.ReportingTZ.value)
		if errors.Is(err, store.ErrBadTimeZone) {
			writeFieldError(w, "reporting_tz", "must be an IANA time zone such as Europe/Berlin")
			return
		}
		if err != nil {
			o.Logger.Error("change reporting time zone failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "the time zone could not be changed")
			return
		}
		org, err := o.Org.OrgInfo(r.Context())
		if err != nil {
			o.Logger.Error("load org failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "could not load the organization")
			return
		}
		rebuild := map[string]any{"changed": res.Changed, "rows": res.DaysRebuilt, "rebuilt_from": nil}
		if res.RebuiltFrom != nil {
			rebuild["rebuilt_from"] = res.RebuiltFrom.Format(time.DateOnly)
		}
		if res.Changed {
			o.Logger.Info("reporting time zone changed", "tz", org.ReportingTZ, "rows_rebuilt", res.DaysRebuilt)
		}
		writeJSON(w, http.StatusOK, map[string]any{"org": toOrgJSON(org), "rebuild": rebuild})
	}))
}
