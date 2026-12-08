// Package api serves the HTTP API, health checks and the dashboard.
package api

import (
	"context"
	"encoding/json"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// Options configure the handler.
type Options struct {
	Logger *slog.Logger
	// Ready reports whether the server can serve traffic (database up, schema migrated).
	Ready func(ctx context.Context) error
	// Web holds the built dashboard. If nil, "/" explains how to build it.
	Web fs.FS
	// Devices serves enrollment and device authentication. If nil, those endpoints are not mounted.
	Devices DeviceStore
	// Ingest stores events from collectors. Mounted only together with Devices.
	Ingest IngestStore
	// Users serves dashboard sign-in. If nil, those endpoints are not mounted.
	Users UserStore
	// Reports serves the dashboard reports. Mounted only together with Users.
	Reports ReportStore
	// Identity serves people, teams and actors (admins only). Mounted only together with Users.
	Identity IdentityStore
	// Org serves the organization settings (admins only). Mounted only together with Users.
	Org OrgStore
	// Integrations configures and runs vendor API importers (admins only). Mounted only together with Users.
	Integrations IntegrationService
	// Budgets serves budgets and their spend. Mounted only together with Users.
	Budgets BudgetStore
	// Channels manages where alerts go (admins only). Mounted only together with Users.
	Channels ChannelService
	// Alerts serves the alert history and the runaway-session rule. Mounted only together with Users.
	Alerts AlertStore
	// MyData shows a signed-in user what is stored about them. Mounted only together with Users.
	MyData MyDataStore
	// InsecureDev serves plain HTTP to other machines (TOKENKITTY_INSECURE_DEV=1, test setups only).
	InsecureDev bool
	// RawRetention is how long raw usage events are kept; older ones are refused at ingest.
	RawRetention time.Duration
	// Audit serves the audit log (admins only). Mounted only together with Users.
	Audit AuditStore
	// OIDC turns on sign-in through an identity provider. Mounted only together with Users.
	OIDC *OIDCOptions
}

// NewHandler returns the server's root HTTP handler.
func NewHandler(o Options) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
		defer cancel()
		if err := o.Ready(ctx); err != nil {
			o.Logger.Warn("not ready", "err", err)
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	if o.Devices != nil {
		// codes are 100 random bits; the limit keeps guessing from loading the database
		enrolls := newRateLimiter(30, time.Minute)
		mux.HandleFunc("POST /api/v1/enroll", limited(enrolls, clientIP, enrollHandler(o)))
		mux.HandleFunc("GET /api/v1/device", requireDevice(o, deviceHandler))
		if o.Ingest != nil {
			// 60 a minute per device (docs/API.md); the collector keeps refused batches and retries
			ingests := newRateLimiter(60, time.Minute)
			byDevice := func(r *http.Request) string { return deviceFrom(r.Context()).ID }
			mux.HandleFunc("POST /api/v1/ingest/events", requireDevice(o, limited(ingests, byDevice, ingestHandler(o))))
		}
	}
	if o.Users != nil {
		limit := newLoginLimiter()
		mux.HandleFunc("POST /api/v1/auth/login", loginHandler(o, limit))
		mux.HandleFunc("POST /api/v1/auth/logout", logoutHandler(o))
		mux.HandleFunc("GET /api/v1/auth/methods", authMethodsHandler(o))
		if o.OIDC != nil {
			mountOIDC(mux, o)
		}
		mux.HandleFunc("GET /api/v1/me", requireUser(o, meHandler(o)))
		if o.Reports != nil {
			mux.HandleFunc("GET /api/v1/summary", requireUser(o, summaryHandler(o)))
			mux.HandleFunc("GET /api/v1/timeseries", requireUser(o, timeseriesHandler(o)))
			mux.HandleFunc("GET /api/v1/breakdown", requireUser(o, breakdownHandler(o)))
			mux.HandleFunc("GET /api/v1/efficiency", requireUser(o, efficiencyHandler(o)))
			mux.HandleFunc("GET /api/v1/sessions", requireUser(o, sessionsHandler(o)))
			mux.HandleFunc("GET /api/v1/export.csv", requireUser(o, exportHandler(o)))
		}
		if o.Identity != nil {
			mountIdentity(mux, o)
		}
		if o.Org != nil {
			mountOrg(mux, o)
		}
		if o.Integrations != nil {
			mountIntegrations(mux, o)
		}
		if o.Budgets != nil {
			mountBudgets(mux, o)
		}
		if o.Channels != nil {
			mountChannels(mux, o)
		}
		if o.Alerts != nil {
			mountAlerts(mux, o)
		}
		if o.MyData != nil {
			mux.HandleFunc("GET /api/v1/me/data", requireUser(o, myDataHandler(o)))
		}
		if o.Audit != nil {
			mux.HandleFunc("GET /api/v1/audit", requireUser(o, auditHandler(o), store.RoleAdmin))
		}
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusNotFound, "not_found", "no such endpoint")
	})
	mux.Handle("/", webHandler(o.Web))
	return logRequests(o.Logger, httpsOnly(o.InsecureDev, securityHeaders(crossOrigin(mux))))
}

// crossOrigin refuses state-changing requests (POST, PATCH, DELETE...) that a
// browser sends from another site, so a session cookie cannot be used for
// cross-site request forgery. Requests without browser headers, such as the
// collector's, are not affected.
func crossOrigin(next http.Handler) http.Handler {
	p := http.NewCrossOriginProtection()
	p.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeError(w, http.StatusForbidden, "cross_origin", "cross-origin request refused")
	}))
	return p.Handler(next)
}

// webHandler serves the dashboard and falls back to index.html for app routes.
func webHandler(web fs.FS) http.Handler {
	if web == nil {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			_, _ = w.Write([]byte("Tokenkitty server is running. The dashboard is not built into this binary (build with `task build`).\n"))
		})
	}
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			writeError(w, http.StatusMethodNotAllowed, "method_not_allowed", "method not allowed")
			return
		}
		name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if _, err := fs.Stat(web, name); err != nil && path.Ext(name) == "" {
			// a client-side route such as /people: let the app handle it
			http.ServeFileFS(w, r, web, "index.html")
			return
		}
		files.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		if isHTTPS(r) {
			h.Set("Strict-Transport-Security", "max-age=31536000")
		}
		if strings.HasPrefix(r.URL.Path, "/api/") {
			h.Set("Cache-Control", "no-store")
		} else {
			h.Set("Content-Security-Policy", csp)
		}
		next.ServeHTTP(w, r)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

// logRequests logs one line per request. Health checks log only at debug level.
func logRequests(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		level := slog.LevelInfo
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			level = slog.LevelDebug
		}
		logger.Log(r.Context(), level, "request",
			"method", r.Method, "path", r.URL.Path, "status", sw.status, "duration_ms", time.Since(start).Milliseconds())
	})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// writeError writes the API error shape: {"error": {"code", "message", "details"}}.
func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]any{"error": map[string]any{"code": code, "message": message, "details": map[string]any{}}})
}
