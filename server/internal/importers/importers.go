// Package importers pulls usage from vendor admin APIs on a schedule (M3.1).
//
// Each vendor implements Importer. The Service keeps their credentials sealed
// in the database (D49), runs every enabled importer hourly, and re-fetches
// the last two days on each run, because vendors finalize usage late. The
// store replaces re-fetched events, so corrections reach the totals (D48).
package importers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"
	"unicode"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// Field is one credential an importer needs, such as an admin API key.
type Field struct {
	Name     string // JSON key, e.g. "api_key"
	Label    string // shown in the UI
	Secret   bool   // a password field; never shown again once saved
	Required bool
	Help     string
}

// Credentials are an importer's field values.
type Credentials map[string]string

// Importer reads one vendor's usage API.
type Importer interface {
	Name() string // stable id, e.g. "anthropic"
	Label() string
	Fields() []Field
	// Test checks the credentials with a cheap request.
	Test(ctx context.Context, c Credentials) error
	// Fetch returns the usage from from (inclusive) to to (exclusive).
	Fetch(ctx context.Context, c Credentials, from, to time.Time) ([]event.ImportedEvent, error)
}

// Syncer is an integration that stores something other than usage events,
// such as GitHub's merged PRs (M4.2). When an Importer is also a Syncer, runs
// call Sync instead of Fetch: it stores what it reads itself and reports how
// many items it read and how many were new or changed.
type Syncer interface {
	Sync(ctx context.Context, c Credentials, from, to time.Time) (fetched, changed int, err error)
}

// Store is what the importers need from storage.
type Store interface {
	Integrations(ctx context.Context) ([]store.Integration, error)
	Integration(ctx context.Context, name string) (store.Integration, error)
	SaveIntegration(ctx context.Context, by, name string, enabled *bool, credentials []byte, fields []string) error
	DeleteIntegration(ctx context.Context, by, name string) error
	ClaimRun(ctx context.Context, name string, now time.Time, stale time.Duration) (*time.Time, bool, error)
	FinishRun(ctx context.Context, name string, now, until time.Time, imported int, runErr string) error
	IngestImported(ctx context.Context, events []event.ImportedEvent) (store.IngestResult, error)
}

// Errors the API turns into responses.
var (
	ErrUnknown       = errors.New("no such integration")
	ErrNoSecretKey   = errors.New("set TOKENKITTY_SECRET_KEY on the server to store integration credentials")
	ErrNotConfigured = errors.New("the integration has no credentials yet")
	ErrBusy          = errors.New("the integration is already running")
)

// FieldError says which credential field is wrong.
type FieldError struct{ Field, Problem string }

func (e *FieldError) Error() string { return e.Field + ": " + e.Problem }

// Defaults for the schedule.
const (
	DefaultEvery    = time.Hour
	DefaultBackfill = 30 * 24 * time.Hour // the first run imports this far back
	Refetch         = 48 * time.Hour      // every run re-reads this much before the cursor
	staleClaim      = 2 * time.Hour       // a run older than this is assumed crashed
	maxValueLen     = 4096
)

// Service configures and runs importers.
type Service struct {
	Store     Store
	Box       *auth.Box // nil when TOKENKITTY_SECRET_KEY is not set
	Importers []Importer
	Logger    *slog.Logger
	Now       func() time.Time
	Backfill  time.Duration
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Service) lookup(name string) (Importer, bool) {
	for _, imp := range s.Importers {
		if imp.Name() == name {
			return imp, true
		}
	}
	return nil, false
}

// CanStoreCredentials reports whether TOKENKITTY_SECRET_KEY is set.
func (s *Service) CanStoreCredentials() bool { return s.Box != nil }

// Status is an importer as the admin sees it. Credential values are never included.
type Status struct {
	Name, Label    string
	Fields         []Field
	Configured     bool     // credentials are stored
	CredentialsSet []string // names of the fields that have a value
	Enabled        bool
	Run            store.ImporterRun
}

// List returns every available importer with its configuration and last run.
func (s *Service) List(ctx context.Context) ([]Status, error) {
	saved, err := s.Store.Integrations(ctx)
	if err != nil {
		return nil, err
	}
	byName := map[string]store.Integration{}
	for _, i := range saved {
		byName[i.Name] = i
	}
	out := make([]Status, 0, len(s.Importers))
	for _, imp := range s.Importers {
		out = append(out, s.status(imp, byName[imp.Name()]))
	}
	return out, nil
}

func (s *Service) status(imp Importer, i store.Integration) Status {
	st := Status{Name: imp.Name(), Label: imp.Label(), Fields: imp.Fields(), Enabled: i.Enabled, Run: i.Run, Configured: len(i.Credentials) > 0}
	if creds, err := s.open(imp.Name(), i.Credentials); err == nil {
		for _, f := range imp.Fields() {
			if creds[f.Name] != "" {
				st.CredentialsSet = append(st.CredentialsSet, f.Name)
			}
		}
	}
	return st
}

func label(name string) string { return "integration:" + name }

func (s *Service) open(name string, sealed []byte) (Credentials, error) {
	if len(sealed) == 0 {
		return Credentials{}, nil
	}
	if s.Box == nil {
		return nil, ErrNoSecretKey
	}
	plain, err := s.Box.Open(sealed, label(name))
	if err != nil {
		return nil, err
	}
	var c Credentials
	if err := json.Unmarshal(plain, &c); err != nil {
		return nil, auth.ErrSealed
	}
	return c, nil
}

// checkValues rejects unknown fields and odd values.
func checkValues(imp Importer, c Credentials) error {
	for k, v := range c {
		if !slices.ContainsFunc(imp.Fields(), func(f Field) bool { return f.Name == k }) {
			return &FieldError{k, "unknown field"}
		}
		if len(v) > maxValueLen {
			return &FieldError{k, "too long"}
		}
		for _, r := range v {
			if unicode.IsControl(r) {
				return &FieldError{k, "must not contain control characters"}
			}
		}
	}
	return nil
}

func missing(imp Importer, c Credentials) error {
	for _, f := range imp.Fields() {
		if f.Required && c[f.Name] == "" {
			return &FieldError{f.Name, "is required"}
		}
	}
	return nil
}

// Configure saves an integration. Given credential fields replace the stored
// ones; fields not given are kept, so an integration can be switched on or off
// without sending its key again. Enabling requires every required field.
func (s *Service) Configure(ctx context.Context, by, name string, enabled *bool, given Credentials) (Status, error) {
	imp, ok := s.lookup(name)
	if !ok {
		return Status{}, ErrUnknown
	}
	if err := checkValues(imp, given); err != nil {
		return Status{}, err
	}
	current, err := s.Store.Integration(ctx, name)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return Status{}, err
	}
	creds, err := s.open(name, current.Credentials)
	if err != nil {
		return Status{}, err
	}
	var sealed []byte
	var changed []string
	if len(given) > 0 {
		if s.Box == nil {
			return Status{}, ErrNoSecretKey
		}
		for k, v := range given {
			creds[k] = v
			changed = append(changed, k)
		}
		slices.Sort(changed)
		plain, _ := json.Marshal(creds)
		sealed = s.Box.Seal(plain, label(name))
	}
	if enabled != nil && *enabled {
		if err := missing(imp, creds); err != nil {
			return Status{}, err
		}
	}
	if err := s.Store.SaveIntegration(ctx, by, name, enabled, sealed, changed); err != nil {
		return Status{}, err
	}
	saved, err := s.Store.Integration(ctx, name)
	if err != nil {
		return Status{}, err
	}
	return s.status(imp, saved), nil
}

// Remove deletes an integration's settings and cursor.
func (s *Service) Remove(ctx context.Context, by, name string) error {
	if _, ok := s.lookup(name); !ok {
		return ErrUnknown
	}
	err := s.Store.DeleteIntegration(ctx, by, name)
	if errors.Is(err, store.ErrNotFound) {
		return ErrNotConfigured
	}
	return err
}

// Test checks credentials: the given ones, filled in with the stored ones.
func (s *Service) Test(ctx context.Context, name string, given Credentials) error {
	imp, ok := s.lookup(name)
	if !ok {
		return ErrUnknown
	}
	if err := checkValues(imp, given); err != nil {
		return err
	}
	creds := Credentials{}
	if current, err := s.Store.Integration(ctx, name); err == nil {
		if creds, err = s.open(name, current.Credentials); err != nil {
			return err
		}
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	for k, v := range given {
		creds[k] = v
	}
	if err := missing(imp, creds); err != nil {
		return err
	}
	return imp.Test(ctx, creds)
}

// Result describes one run.
type Result struct {
	From, To  time.Time
	Fetched   int
	Ingest    store.IngestResult
	Cancelled bool
}

// RunNow imports one integration's usage, whether or not it is enabled.
func (s *Service) RunNow(ctx context.Context, name string) (Result, error) {
	imp, ok := s.lookup(name)
	if !ok {
		return Result{}, ErrUnknown
	}
	current, err := s.Store.Integration(ctx, name)
	if errors.Is(err, store.ErrNotFound) || (err == nil && len(current.Credentials) == 0) {
		return Result{}, ErrNotConfigured
	}
	if err != nil {
		return Result{}, err
	}
	creds, err := s.open(name, current.Credentials)
	if err != nil {
		return Result{}, err
	}
	return s.run(ctx, imp, creds)
}

func (s *Service) run(ctx context.Context, imp Importer, creds Credentials) (Result, error) {
	now := s.now().UTC()
	cursor, ok, err := s.Store.ClaimRun(ctx, imp.Name(), now, staleClaim)
	if err != nil {
		return Result{}, err
	}
	if !ok {
		return Result{}, ErrBusy
	}
	res := Result{To: now}
	backfill := s.Backfill
	if backfill <= 0 {
		backfill = DefaultBackfill
	}
	if cursor == nil {
		res.From = now.Add(-backfill)
	} else {
		res.From = cursor.Add(-Refetch)
	}

	var runErr error
	if sy, ok := imp.(Syncer); ok {
		var changed int
		res.Fetched, changed, runErr = sy.Sync(ctx, creds, res.From, res.To)
		res.Ingest = store.IngestResult{Accepted: changed, Duplicates: res.Fetched - changed}
	} else {
		var events []event.ImportedEvent
		events, runErr = imp.Fetch(ctx, creds, res.From, res.To)
		if runErr == nil {
			res.Fetched = len(events)
			res.Ingest, runErr = s.Store.IngestImported(ctx, events)
		}
	}
	msg := ""
	if runErr != nil {
		msg = runErr.Error()
	}
	// record the outcome even if the request was cancelled meanwhile
	finishCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	if err := s.Store.FinishRun(finishCtx, imp.Name(), s.now().UTC(), res.To, res.Ingest.Accepted+res.Ingest.Duplicates, msg); err != nil {
		return res, errors.Join(runErr, err)
	}
	if runErr != nil {
		return res, fmt.Errorf("%s: %w", imp.Name(), runErr)
	}
	return res, nil
}

// RunAll runs every enabled integration once, one after another.
func (s *Service) RunAll(ctx context.Context) {
	saved, err := s.Store.Integrations(ctx)
	if err != nil {
		s.Logger.Error("list integrations failed", "err", err)
		return
	}
	for _, i := range saved {
		imp, ok := s.lookup(i.Name)
		if !ok || !i.Enabled || len(i.Credentials) == 0 {
			continue
		}
		creds, err := s.open(i.Name, i.Credentials)
		if err != nil {
			s.Logger.Error("open integration credentials failed", "integration", i.Name, "err", err)
			continue
		}
		res, err := s.run(ctx, imp, creds)
		switch {
		case errors.Is(err, ErrBusy):
			s.Logger.Info("integration already running elsewhere", "integration", i.Name)
		case err != nil:
			s.Logger.Warn("import failed", "integration", i.Name, "err", err)
		default:
			s.Logger.Info("imported", "integration", i.Name, "fetched", res.Fetched, "new", res.Ingest.Accepted,
				"known", res.Ingest.Duplicates, "rejected", res.Ingest.Rejected)
		}
	}
}

// Schedule runs every enabled integration now and then every interval,
// until ctx ends.
func (s *Service) Schedule(ctx context.Context, every time.Duration) {
	if len(s.Importers) == 0 {
		return
	}
	if every <= 0 {
		every = DefaultEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s.RunAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
