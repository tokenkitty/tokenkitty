// Package store owns the Postgres connection, migrations and queries.
package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/pgx/v5" // registers the pgx5:// driver
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tokenkitty/tokenkitty/internal/id"
	"github.com/tokenkitty/tokenkitty/server/migrations"
)

// Open connects to Postgres, retrying until ctx ends so the server can start
// while the database is still coming up.
func Open(ctx context.Context, databaseURL string) (*pgxpool.Pool, error) {
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, fmt.Errorf("open database: %w", err)
	}
	for {
		err = pool.Ping(ctx)
		if err == nil {
			return pool, nil
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, fmt.Errorf("connect to database: %w", err)
		case <-time.After(time.Second):
		}
	}
}

func newMigrate(databaseURL string) (*migrate.Migrate, error) {
	rest, ok := strings.CutPrefix(databaseURL, "postgres://")
	if !ok {
		rest, ok = strings.CutPrefix(databaseURL, "postgresql://")
	}
	if !ok {
		return nil, errors.New("DATABASE_URL must start with postgres:// or postgresql://")
	}
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return nil, fmt.Errorf("load migrations: %w", err)
	}
	m, err := migrate.NewWithSourceInstance("iofs", src, "pgx5://"+rest)
	if err != nil {
		return nil, fmt.Errorf("prepare migrations: %w", err)
	}
	return m, nil
}

func closeMigrate(m *migrate.Migrate, err error) error {
	srcErr, dbErr := m.Close()
	return errors.Join(err, srcErr, dbErr)
}

// MigrateUp applies every pending migration.
func MigrateUp(databaseURL string) (err error) {
	m, err := newMigrate(databaseURL)
	if err != nil {
		return err
	}
	defer func() { err = closeMigrate(m, err) }()
	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// MigrateDown reverts every migration. Used by tests and for local development.
func MigrateDown(databaseURL string) (err error) {
	m, err := newMigrate(databaseURL)
	if err != nil {
		return err
	}
	defer func() { err = closeMigrate(m, err) }()
	if err := m.Down(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("revert migrations: %w", err)
	}
	return nil
}

// SchemaVersion returns the applied migration version and whether a failed
// migration left the schema dirty. Version 0 means no migrations have run.
func SchemaVersion(ctx context.Context, db *pgxpool.Pool) (version uint, dirty bool, err error) {
	var v int64
	err = db.QueryRow(ctx, `SELECT version, dirty FROM schema_migrations LIMIT 1`).Scan(&v, &dirty)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, fmt.Errorf("read schema version: %w", err)
	}
	return uint(v), dirty, nil // #nosec G115 -- migration versions are small positive numbers
}

// Ready reports whether the database answers and every migration is applied.
func Ready(ctx context.Context, db *pgxpool.Pool) error {
	want, err := migrations.Latest()
	if err != nil {
		return err
	}
	got, dirty, err := SchemaVersion(ctx, db)
	switch {
	case err != nil:
		return err
	case dirty:
		return fmt.Errorf("schema version %d is dirty: a migration failed", got)
	case got != want:
		return fmt.Errorf("schema version %d, want %d", got, want)
	}
	return nil
}

// Org is the organization that owns all data. v1 has exactly one.
type Org struct {
	ID          string
	Name        string
	ReportingTZ string
}

// EnsureOrg returns the organization, creating it on first run with the given
// name and reporting time zone. Later runs keep the stored values.
func EnsureOrg(ctx context.Context, db *pgxpool.Pool, name, reportingTZ string) (org Org, created bool, err error) {
	err = pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		// serialize first-run setup across servers starting together
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('tokenkitty:ensure_org'))`); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `SELECT id::text, name, reporting_tz FROM orgs ORDER BY created_at, id LIMIT 1`).
			Scan(&org.ID, &org.Name, &org.ReportingTZ)
		if err == nil {
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		org = Org{ID: id.New(), Name: name, ReportingTZ: reportingTZ}
		created = true
		_, err = tx.Exec(ctx, `INSERT INTO orgs (id, name, reporting_tz) VALUES ($1, $2, $3)`, org.ID, org.Name, org.ReportingTZ)
		return err
	})
	if err != nil {
		return Org{}, false, fmt.Errorf("ensure organization: %w", err)
	}
	return org, created, nil
}
