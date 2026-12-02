package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/collector"
	"github.com/tokenkitty/tokenkitty/collector/agent"
	"github.com/tokenkitty/tokenkitty/collector/client"
	"github.com/tokenkitty/tokenkitty/collector/config"
	"github.com/tokenkitty/tokenkitty/collector/state"
	"github.com/tokenkitty/tokenkitty/internal/buildinfo"
)

var errNotEnrolled = errors.New("this machine is not enrolled; run `tokenkitty enroll --server URL --code CODE --email EMAIL` first")

// loadConfig returns the enrollment, or errNotEnrolled.
func loadConfig(d deps) (config.Config, error) {
	cfg, err := config.Load(config.Path(d.configDir))
	if errors.Is(err, fs.ErrNotExist) {
		return config.Config{}, errNotEnrolled
	}
	return cfg, err
}

func newAgent(d deps, db *state.DB, cfg config.Config, log *slog.Logger) *agent.Agent {
	a := &agent.Agent{
		Sources: collector.Sources(buildinfo.Version),
		Env:     d.env,
		State:   db,
		Log:     log,
		Now:     d.now,
	}
	if cfg.Server != "" {
		a.Client = client.New(cfg.Server, cfg.DeviceToken)
	}
	return a
}

func runScan(ctx context.Context, args []string, d deps) error {
	flags := flag.NewFlagSet("scan", flag.ContinueOnError)
	flags.SetOutput(d.stderr)
	sinceFlag := flags.String("since", "", "only send events from this period: Nd, Nh or YYYY-MM-DD (default: everything)")
	dryRun := flags.Bool("dry-run", false, "print the events that would be sent, one JSON object per line, and change nothing")
	rescan := flags.Bool("rescan", false, "read everything again and re-send it, so the server learns what the collector knows now (such as subscription plans); nothing is counted twice")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", flags.Arg(0))
	}
	var since time.Time
	if *sinceFlag != "" {
		var err error
		if since, err = parseSince(*sinceFlag, d.now(), d.loc); err != nil {
			return err
		}
	}

	cfg, err := loadConfig(d)
	if err != nil && (!*dryRun || !errors.Is(err, errNotEnrolled)) {
		return err
	}
	db, err := state.Open(state.Path(d.configDir))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	a := newAgent(d, db, cfg, slog.New(slog.NewTextHandler(d.stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))

	if *dryRun {
		n, err := a.DryRun(ctx, since, d.stdout)
		if err == nil {
			fmt.Fprintf(d.stderr, "%d events would be sent. Nothing was sent or saved.\n", n)
		}
		return err
	}

	a.Rescan = *rescan
	res, err := a.Scan(ctx, since)
	if err != nil {
		return err
	}
	fmt.Fprintf(d.stdout, "Read %s new events from %s files.\n", thousands(int64(res.Events)), thousands(int64(res.Files)))
	sent, syncErr := a.Sync(ctx, true)
	_, queued, _, _ := db.Status(ctx)
	if syncErr != nil {
		fmt.Fprintf(d.stdout, "Could not send: %v\n%s events are saved and will be sent next time.\n", syncErr, thousands(int64(queued)))
		return errors.New("sync failed")
	}
	fmt.Fprintf(d.stdout, "Sent to %s: %s new, %s already known", cfg.Server, thousands(int64(sent.Accepted)), thousands(int64(sent.Duplicates)))
	if sent.Rejected > 0 {
		fmt.Fprintf(d.stdout, ", %s rejected", thousands(int64(sent.Rejected)))
	}
	fmt.Fprintln(d.stdout, ".")
	return nil
}

func runDaemon(ctx context.Context, args []string, d deps) error {
	flags := flag.NewFlagSet("daemon", flag.ContinueOnError)
	flags.SetOutput(d.stderr)
	interval := flags.Duration("interval", 10*time.Minute, "time between scans")
	logFile := flags.String("log-file", "", "write logs to this file instead of stderr (used by install-service)")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *interval < time.Minute {
		return errors.New("--interval must be at least 1m")
	}

	logOut := d.stderr
	if *logFile != "" {
		f, err := openLog(*logFile)
		if err != nil {
			return err
		}
		defer func() { _ = f.Close() }()
		logOut = f
		detachConsole() // running as a background service: no console window
	}
	log := slog.New(slog.NewJSONHandler(logOut, nil))

	if _, err := loadConfig(d); err != nil {
		return err
	}
	db, err := state.Open(state.Path(d.configDir))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	log.Info("collector started", "version", buildinfo.Version, "interval", interval.String())

	for {
		cycle(ctx, d, db, log)
		select {
		case <-ctx.Done():
			log.Info("collector stopped")
			return nil
		case <-time.After(*interval):
		}
	}
}

// cycle scans and syncs once. It reloads the config so a re-enrollment takes effect.
func cycle(ctx context.Context, d deps, db *state.DB, log *slog.Logger) {
	cfg, err := loadConfig(d)
	if err != nil {
		log.Error("cannot read enrollment", "err", err)
		return
	}
	a := newAgent(d, db, cfg, log)
	res, err := a.Scan(ctx, time.Time{})
	if err != nil {
		log.Error("scan failed", "err", err)
		return
	}
	sent, err := a.Sync(ctx, false)
	switch {
	case errors.Is(err, agent.ErrRevoked):
		log.Error("device token rejected; events stay queued until the machine is enrolled again", "err", err)
	case err != nil:
		st, _ := db.LoadSync(ctx)
		log.Warn("sync failed; events stay queued", "err", err, "next_attempt", st.NextAttemptAt)
	default:
		log.Info("cycle done", "read", res.Events, "accepted", sent.Accepted, "duplicates", sent.Duplicates, "rejected", sent.Rejected)
	}
}

// openLog opens the log file for appending, starting over when it passes 5 MB.
func openLog(path string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err == nil && info.Size() > 5<<20 {
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600) // #nosec G304 -- path from the service definition
}

func runStatus(ctx context.Context, args []string, d deps) error {
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	flags.SetOutput(d.stderr)
	offline := flags.Bool("offline", false, "do not contact the server")
	if err := flags.Parse(args); err != nil {
		return err
	}
	cfg, err := loadConfig(d)
	if err != nil {
		return err
	}
	db, err := state.Open(state.Path(d.configDir))
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	stats, queued, queuedBytes, err := db.Status(ctx)
	if err != nil {
		return err
	}
	st, err := db.LoadSync(ctx)
	if err != nil {
		return err
	}

	w := d.stdout
	line := func(label, value string) { fmt.Fprintf(w, "%-12s %s\n", label+":", value) }
	line("Server", cfg.Server)
	line("Device", cfg.DeviceID)
	if !*offline {
		line("Connection", connection(ctx, cfg))
	}
	if st.LastSuccessAt.IsZero() {
		line("Last sync", "never")
	} else {
		line("Last sync", fmt.Sprintf("%s (%s events sent in total)", when(st.LastSuccessAt, d), thousands(st.Sent)))
	}
	line("Queue", fmt.Sprintf("%s events waiting (%s KB)", thousands(int64(queued)), thousands(queuedBytes/1024)))
	if st.LastError != "" {
		line("Last error", st.LastError)
		if !st.NextAttemptAt.IsZero() {
			line("Next retry", when(st.NextAttemptAt, d))
		}
	}
	if st.Dropped > 0 {
		line("Dropped", thousands(st.Dropped)+" events (buffer full or refused by the server)")
	}

	fmt.Fprintln(w)
	if len(stats) == 0 {
		fmt.Fprintln(w, "No scans yet. Run `tokenkitty scan`, or install the background service with `tokenkitty install-service`.")
		return nil
	}
	fmt.Fprintf(w, "%-18s %6s %12s  %-16s  %-16s  %s\n", "SOURCE", "FILES", "EVENTS READ", "LAST EVENT", "LAST SCAN", "ERROR")
	for _, s := range stats {
		errText := "-"
		if s.LastError != "" {
			errText = s.LastError
		}
		fmt.Fprintf(w, "%-18s %6s %12s  %-16s  %-16s  %s\n", s.Source, thousands(int64(s.Files)), thousands(s.EventsRead),
			when(s.LastEventAt, d), when(s.LastScanAt, d), errText)
	}
	return nil
}

func connection(ctx context.Context, cfg config.Config) string {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	_, err := client.New(cfg.Server, cfg.DeviceToken).WhoAmI(ctx)
	var apiErr *client.APIError
	switch {
	case err == nil:
		return "ok"
	case errors.As(err, &apiErr) && apiErr.Status == 401:
		return "device token rejected (revoked?); run `tokenkitty enroll --force`"
	default:
		return "unreachable: " + err.Error()
	}
}

func when(t time.Time, d deps) string {
	if t.IsZero() {
		return "-"
	}
	return t.In(d.loc).Format("2006-01-02 15:04")
}

func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if neg {
		s = "-" + s
	}
	return s
}
