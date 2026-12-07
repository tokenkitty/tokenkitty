package importers

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/pricing"
	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// fake is an importer that records what it is asked and returns one event per day.
type fake struct {
	name     string
	windows  [][2]time.Time
	creds    Credentials
	failNext error
}

func (f *fake) Name() string  { return f.name }
func (f *fake) Label() string { return "Fake vendor" }
func (f *fake) Fields() []Field {
	return []Field{{Name: "api_key", Label: "Admin API key", Secret: true, Required: true}, {Name: "org", Label: "Organization ID"}}
}
func (f *fake) Test(_ context.Context, c Credentials) error {
	f.creds = c
	if c["api_key"] != "good-key" {
		return errors.New("401 unauthorized")
	}
	return nil
}
func (f *fake) Fetch(_ context.Context, c Credentials, from, to time.Time) ([]event.ImportedEvent, error) {
	f.creds = c
	f.windows = append(f.windows, [2]time.Time{from, to})
	if err := f.failNext; err != nil {
		f.failNext = nil
		return nil, err
	}
	var out []event.ImportedEvent
	for d := from.Truncate(24 * time.Hour); d.Before(to); d = d.Add(24 * time.Hour) {
		cost := event.Money(1_000_000) // $1
		out = append(out, event.ImportedEvent{
			UsageEvent: event.UsageEvent{
				EventID: event.AggregateID(event.SourceAnthropicAPI, "a@example.com", d, "claude-sonnet-5"),
				Source:  event.SourceAnthropicAPI, Tool: event.ToolClaudeCode, Origin: event.OriginAPI, Granularity: event.GranularityDaily,
				OccurredAt: d, Model: "claude-sonnet-5", Provider: event.ProviderAnthropic, Tokens: event.Tokens{Input: 10}, Requests: 1,
				CostReportedUSD: &cost, BillingMode: event.BillingAPI,
			},
			Actor: event.Actor{Email: "a@example.com"},
		})
	}
	return out, nil
}

const secretKey = "0123456789abcdef0123456789abcdef"

func testService(t *testing.T, withKey bool) (*Service, *fake, *pgxpool.Pool, *time.Time) {
	t.Helper()
	url := os.Getenv("TOKENKITTY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TOKENKITTY_TEST_DATABASE_URL not set")
	}
	if err := store.MigrateDown(url); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateUp(url); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	org, _, err := store.EnsureOrg(ctx, db, "Acme", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	f := &fake{name: "fake"}
	s := &Service{
		Store:     store.New(db, org.ID, pricing.Default()),
		Importers: []Importer{f},
		Logger:    slog.New(slog.DiscardHandler),
		Now:       func() time.Time { return now },
		Backfill:  3 * 24 * time.Hour,
	}
	if withKey {
		if s.Box, err = auth.NewBox(secretKey); err != nil {
			t.Fatal(err)
		}
	}
	return s, f, db, &now
}

func on() *bool  { v := true; return &v }
func off() *bool { v := false; return &v }

func TestConfigure(t *testing.T) {
	s, f, db, _ := testService(t, true)
	ctx := context.Background()

	cases := []struct {
		name    string
		target  string
		enabled *bool
		creds   Credentials
		want    string // "" means success; otherwise part of the error
	}{
		{"unknown importer", "nope", nil, nil, ErrUnknown.Error()},
		{"unknown field", "fake", nil, Credentials{"token": "x"}, "token: unknown field"},
		{"control characters", "fake", nil, Credentials{"api_key": "a\nb"}, "api_key: must not contain control characters"},
		{"enable without the key", "fake", on(), Credentials{"org": "o1"}, "api_key: is required"},
		{"save the key, disabled", "fake", nil, Credentials{"api_key": "good-key"}, ""},
		{"enable without sending the key again", "fake", on(), nil, ""},
		{"change one field, keep the key", "fake", nil, Credentials{"org": "o2"}, ""},
	}
	for _, tc := range cases {
		st, err := s.Configure(ctx, "", tc.target, tc.enabled, tc.creds)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("%s: %v", tc.name, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("%s: %v, want %q", tc.name, err, tc.want)
		case tc.want == "" && (!st.Configured || st.Name != "fake"):
			t.Errorf("%s: status %+v", tc.name, st)
		}
	}

	list, err := s.List(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list %+v %v", list, err)
	}
	if st := list[0]; !st.Enabled || strings.Join(st.CredentialsSet, ",") != "api_key,org" {
		t.Errorf("status %+v", st)
	}
	if err := s.Test(ctx, "fake", nil); err != nil || f.creds["api_key"] != "good-key" || f.creds["org"] != "o2" {
		t.Errorf("test with stored credentials: %v %v", err, f.creds)
	}
	if err := s.Test(ctx, "fake", Credentials{"api_key": "bad"}); err == nil {
		t.Error("test with a bad key passed")
	}

	// stored sealed: the key appears nowhere in the database, audit log included
	var raw []byte
	var audits string
	if err := db.QueryRow(ctx, `SELECT credentials FROM integrations`).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRow(ctx, `SELECT string_agg(details::text, ' ') FROM audit_log`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "good-key") || strings.Contains(audits, "good-key") {
		t.Error("credential stored or logged in plain text")
	}
	if !strings.Contains(audits, `"credential_fields": ["api_key"]`) {
		t.Errorf("audit does not name the changed field: %s", audits)
	}

	if err := s.Remove(ctx, "", "fake"); err != nil {
		t.Fatal(err)
	}
	if err := s.Remove(ctx, "", "fake"); !errors.Is(err, ErrNotConfigured) {
		t.Errorf("remove twice: %v", err)
	}
}

func TestConfigureWithoutSecretKey(t *testing.T) {
	s, _, _, _ := testService(t, false)
	if _, err := s.Configure(context.Background(), "", "fake", nil, Credentials{"api_key": "k"}); !errors.Is(err, ErrNoSecretKey) {
		t.Errorf("no key: %v", err)
	}
}

func TestRuns(t *testing.T) {
	s, f, db, now := testService(t, true)
	ctx := context.Background()
	if _, err := s.RunNow(ctx, "fake"); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("run before configuring: %v", err)
	}
	if _, err := s.Configure(ctx, "", "fake", on(), Credentials{"api_key": "good-key"}); err != nil {
		t.Fatal(err)
	}

	// first run: the backfill window
	res, err := s.RunNow(ctx, "fake")
	if err != nil || !res.From.Equal(now.Add(-3*24*time.Hour)) || !res.To.Equal(*now) || res.Ingest.Accepted != 4 {
		t.Fatalf("first run %+v %v", res, err)
	}

	// an hour later: from the cursor, minus two days of re-fetch; old days come back as duplicates
	*now = now.Add(time.Hour)
	res, err = s.RunNow(ctx, "fake")
	if err != nil || !res.From.Equal(now.Add(-time.Hour-Refetch)) || res.Ingest.Accepted != 0 || res.Ingest.Duplicates != 3 {
		t.Fatalf("second run %+v %v", res, err)
	}

	// a failing fetch is recorded and leaves the cursor where it was
	f.failNext = errors.New("503 from vendor")
	*now = now.Add(time.Hour)
	if _, err := s.RunNow(ctx, "fake"); err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("failing run: %v", err)
	}
	list, _ := s.List(ctx)
	run := list[0].Run
	if run.LastError != "503 from vendor" || run.Cursor == nil || !run.Cursor.Equal(now.Add(-time.Hour)) || !run.LastSuccessAt.Equal(now.Add(-time.Hour)) {
		t.Errorf("after failure: %+v", run)
	}

	// a run in progress elsewhere blocks this one; a crashed run is taken over after two hours
	if _, err := db.Exec(ctx, `UPDATE importer_state SET running_since = $1`, *now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RunNow(ctx, "fake"); !errors.Is(err, ErrBusy) {
		t.Errorf("busy: %v", err)
	}
	*now = now.Add(3 * time.Hour)
	if _, err := s.RunNow(ctx, "fake"); err != nil {
		t.Errorf("after a stale claim: %v", err)
	}

	var events int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM usage_events WHERE origin = 'api'`).Scan(&events); err != nil || events != 4 {
		t.Errorf("imported events %d %v (one per day, never duplicated)", events, err)
	}
}

func TestRunAllOnlyEnabled(t *testing.T) {
	s, f, _, _ := testService(t, true)
	ctx := context.Background()
	if _, err := s.Configure(ctx, "", "fake", off(), Credentials{"api_key": "good-key"}); err != nil {
		t.Fatal(err)
	}
	s.RunAll(ctx)
	if len(f.windows) != 0 {
		t.Fatalf("a disabled integration ran: %v", f.windows)
	}
	if _, err := s.Configure(ctx, "", "fake", on(), nil); err != nil {
		t.Fatal(err)
	}
	s.RunAll(ctx)
	if len(f.windows) != 1 {
		t.Errorf("runs %d, want 1", len(f.windows))
	}
}

// syncer stores its own data instead of returning usage events.
type syncer struct {
	fake
	fetched, changed int
}

func (s *syncer) Fetch(context.Context, Credentials, time.Time, time.Time) ([]event.ImportedEvent, error) {
	return nil, errors.New("Fetch must not be called on a Syncer")
}

func (s *syncer) Sync(_ context.Context, _ Credentials, from, to time.Time) (int, int, error) {
	s.windows = append(s.windows, [2]time.Time{from, to})
	return s.fetched, s.changed, nil
}

func TestSyncerRuns(t *testing.T) {
	s, _, db, now := testService(t, true)
	ctx := context.Background()
	sy := &syncer{fake: fake{name: "sync"}, fetched: 5, changed: 2}
	s.Importers = []Importer{sy}
	if _, err := s.Configure(ctx, "", "sync", on(), Credentials{"api_key": "good-key"}); err != nil {
		t.Fatal(err)
	}
	res, err := s.RunNow(ctx, "sync")
	if err != nil || res.Fetched != 5 || res.Ingest.Accepted != 2 || res.Ingest.Duplicates != 3 || !res.From.Equal(now.Add(-3*24*time.Hour)) {
		t.Fatalf("run %+v %v", res, err)
	}
	var events int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM usage_events`).Scan(&events)
	list, _ := s.List(ctx)
	if events != 0 || list[0].Run.LastImported != 5 || len(sy.windows) != 1 {
		t.Errorf("events %d, run %+v, windows %v", events, list[0].Run, sy.windows)
	}
}
