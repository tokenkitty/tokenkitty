package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/tokenkitty/tokenkitty/internal/buildinfo"
	"github.com/tokenkitty/tokenkitty/pricing"
	"github.com/tokenkitty/tokenkitty/server/internal/alerts"
	"github.com/tokenkitty/tokenkitty/server/internal/api"
	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/config"
	"github.com/tokenkitty/tokenkitty/server/internal/importers"
	"github.com/tokenkitty/tokenkitty/server/internal/importers/anthropic"
	"github.com/tokenkitty/tokenkitty/server/internal/importers/copilot"
	"github.com/tokenkitty/tokenkitty/server/internal/importers/cursor"
	"github.com/tokenkitty/tokenkitty/server/internal/importers/github"
	"github.com/tokenkitty/tokenkitty/server/internal/importers/openai"
	"github.com/tokenkitty/tokenkitty/server/internal/notify"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
	"github.com/tokenkitty/tokenkitty/server/webui"
)

const usage = `tokenkitty-server runs the Tokenkitty server.

Usage:
  tokenkitty-server [serve]     run the server (configured with environment variables)
  tokenkitty-server healthcheck exit 0 if the local server is ready (for container health checks)
  tokenkitty-server admin ...   manage enrollment codes and devices (see: admin help)
  tokenkitty-server version     print the version
`

// Run runs the tokenkitty-server command line with args (without the program
// name) and returns the exit code.
func Run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "serve":
		if err := serve(ctx, getenv, stdout); err != nil {
			fmt.Fprintln(stderr, "tokenkitty-server:", err)
			return 1
		}
		return 0
	case "healthcheck":
		if err := healthcheck(ctx, getenv); err != nil {
			fmt.Fprintln(stderr, "not ready:", err)
			return 1
		}
		return 0
	case "admin":
		return admin(ctx, args[1:], getenv, stdout, stderr)
	case "version", "--version":
		fmt.Fprintln(stdout, buildinfo.String("tokenkitty-server"))
		return 0
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	default:
		fmt.Fprintf(stderr, "tokenkitty-server: unknown command %q\n\n%s", cmd, usage)
		return 2
	}
}

func serve(ctx context.Context, getenv func(string) string, logOut io.Writer) error {
	cfg, err := config.Load(getenv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	logger := slog.New(slog.NewJSONHandler(logOut, &slog.HandlerOptions{Level: cfg.LogLevel}))
	logger.Info("starting", "version", buildinfo.Version, "listen", cfg.ListenAddr)

	connectCtx, cancel := context.WithTimeout(ctx, 60*time.Second)
	db, err := store.Open(connectCtx, cfg.DatabaseURL)
	cancel()
	if err != nil {
		return err
	}
	defer db.Close()

	if err := store.MigrateUp(cfg.DatabaseURL); err != nil {
		return err
	}
	version, _, err := store.SchemaVersion(ctx, db)
	if err != nil {
		return err
	}
	org, created, err := store.EnsureOrg(ctx, db, cfg.OrgName, cfg.ReportingTZ)
	if err != nil {
		return err
	}
	logger.Info("database ready", "schema_version", version, "org", org.Name, "org_created", created, "reporting_tz", org.ReportingTZ)
	if !created && org.ReportingTZ != cfg.ReportingTZ && getenv("TOKENKITTY_REPORTING_TZ") != "" {
		logger.Warn("TOKENKITTY_REPORTING_TZ only applies on first run; change the time zone in the dashboard settings",
			"stored", org.ReportingTZ, "env", cfg.ReportingTZ)
	}

	st := store.New(db, org.ID, pricing.Default())
	st.RawRetention = time.Duration(cfg.RawRetentionDays) * 24 * time.Hour
	go deleteOldEvents(ctx, st, logger)
	var box *auth.Box
	if cfg.SecretKey != "" {
		if box, err = auth.NewBox(cfg.SecretKey); err != nil {
			return err
		}
	}
	imports := &importers.Service{Store: st, Box: box, Logger: logger, Importers: []importers.Importer{
		&anthropic.Importer{Version: buildinfo.Version},
		&cursor.Importer{Version: buildinfo.Version},
		&copilot.Importer{Version: buildinfo.Version},
		&openai.Importer{Version: buildinfo.Version},
		&github.Importer{Version: buildinfo.Version, Store: st},
	}}
	go imports.Schedule(ctx, importers.DefaultEvery)
	channels := &notify.Service{Store: st, Box: box, SMTP: notify.SMTP{Addr: cfg.SMTPAddr, User: cfg.SMTPUser, Password: cfg.SMTPPassword, From: cfg.SMTPFrom}}
	go (&alerts.Job{Store: st, Sender: channels, Logger: logger, BaseURL: cfg.BaseURL}).Schedule(ctx, alerts.DefaultEvery)
	if err := st.SyncPlanPrices(ctx); err != nil {
		return err
	}
	if err := bootstrapAdmin(ctx, st, cfg, logger); err != nil {
		return err
	}
	var sso *api.OIDCOptions
	if cfg.OIDCIssuer != "" {
		sso = &api.OIDCOptions{Issuer: cfg.OIDCIssuer, ClientID: cfg.OIDCClientID, ClientSecret: cfg.OIDCClientSecret,
			Name: cfg.OIDCName, RedirectURL: cfg.OIDCRedirectURL()}
		logger.Info("sign-in with an identity provider is on", "issuer", cfg.OIDCIssuer, "redirect_url", cfg.OIDCRedirectURL())
	}
	srv := &http.Server{
		Addr: cfg.ListenAddr,
		Handler: api.NewHandler(api.Options{
			Logger:       logger,
			Ready:        func(ctx context.Context) error { return store.Ready(ctx, db) },
			Web:          webui.FS(),
			Devices:      st,
			Ingest:       st,
			Users:        st,
			Reports:      st,
			Identity:     st,
			Org:          st,
			Integrations: imports,
			Budgets:      st,
			Channels:     channels,
			Alerts:       st,
			MyData:       st,
			InsecureDev:  cfg.InsecureDev,
			RawRetention: st.RawRetention,
			Audit:        st,
			OIDC:         sso,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}

	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	select {
	case err := <-errc:
		return fmt.Errorf("http server: %w", err)
	case <-ctx.Done():
	}

	logger.Info("shutting down")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// deleteOldEvents deletes raw usage events past the retention period now and
// then once a day (D65). Daily totals and sessions are kept.
func deleteOldEvents(ctx context.Context, st *store.Store, logger *slog.Logger) {
	t := time.NewTicker(24 * time.Hour)
	defer t.Stop()
	for {
		n, err := st.DeleteOldEvents(ctx)
		switch {
		case err != nil && ctx.Err() == nil:
			logger.Error("delete old raw events failed", "err", err)
		case n > 0:
			logger.Info("deleted old raw events", "events", n, "kept_days", int(st.RawRetention.Hours()/24))
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// bootstrapAdmin creates the first dashboard admin from the environment when
// there are no accounts yet, and otherwise explains how to get one.
func bootstrapAdmin(ctx context.Context, st *store.Store, cfg config.Config, logger *slog.Logger) error {
	if cfg.AdminEmail != "" {
		created, err := st.BootstrapAdmin(ctx, cfg.AdminEmail, auth.HashPassword(cfg.AdminPassword))
		if err != nil {
			return fmt.Errorf("create admin account: %w", err)
		}
		if created {
			logger.Info("created the first admin account from TOKENKITTY_ADMIN_EMAIL", "email", cfg.AdminEmail)
		}
		return nil
	}
	users, err := st.ListUsers(ctx)
	if err != nil {
		return err
	}
	if len(users) == 0 {
		logger.Warn("no dashboard accounts yet: set TOKENKITTY_ADMIN_EMAIL and TOKENKITTY_ADMIN_PASSWORD and restart, " +
			"or run: tokenkitty-server admin create-user --email <email> --role admin")
	}
	return nil
}

// healthcheck asks the server on this machine whether it is ready.
func healthcheck(ctx context.Context, getenv func(string) string) error {
	addr := getenv("TOKENKITTY_LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return fmt.Errorf("bad TOKENKITTY_LISTEN_ADDR %q: %w", addr, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+net.JoinHostPort(host, port)+"/readyz", nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("readyz returned %s", resp.Status)
	}
	return nil
}
