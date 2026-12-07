package store

import (
	"context"
	"os"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tokenkitty/tokenkitty/server/migrations"
)

// testDB returns a migrated, empty database, or skips the test when
// TOKENKITTY_TEST_DATABASE_URL is not set (run `task test:db` locally).
// The database is wiped: never point it at real data.
func testDB(t *testing.T) (*pgxpool.Pool, string) {
	t.Helper()
	url := os.Getenv("TOKENKITTY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TOKENKITTY_TEST_DATABASE_URL not set")
	}
	if err := MigrateDown(url); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if err := MigrateUp(url); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db, url
}

func tables(t *testing.T, db *pgxpool.Pool) []string {
	t.Helper()
	rows, err := db.Query(context.Background(),
		`SELECT table_name FROM information_schema.tables WHERE table_schema = 'public' AND table_name <> 'schema_migrations' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		names = append(names, n)
	}
	return names
}

func TestMigrations(t *testing.T) {
	db, url := testDB(t)
	ctx := context.Background()

	want := []string{"actors", "alert_events", "audit_log", "budgets", "cost_daily_effective", "devices", "enrollment_codes", "importer_state", "integrations", "notification_channels", "orgs", "people",
		"plan_prices", "plan_usage", "price_overrides", "pull_requests", "runaway_rules", "sessions", "teams", "usage_daily", "usage_events", "user_sessions", "users"}
	if got := tables(t, db); !slices.Equal(got, want) {
		t.Fatalf("tables = %v\nwant %v", got, want)
	}
	if err := Ready(ctx, db); err != nil {
		t.Errorf("Ready after migrating: %v", err)
	}

	// running again is a no-op
	if err := MigrateUp(url); err != nil {
		t.Errorf("second MigrateUp: %v", err)
	}

	// down removes everything, and up works again
	if err := MigrateDown(url); err != nil {
		t.Fatal(err)
	}
	if got := tables(t, db); len(got) != 0 {
		t.Errorf("tables left after down: %v", got)
	}
	if err := Ready(ctx, db); err == nil {
		t.Error("Ready = nil with no schema")
	}
	if err := MigrateUp(url); err != nil {
		t.Fatal(err)
	}
	if err := Ready(ctx, db); err != nil {
		t.Errorf("Ready after re-migrating: %v", err)
	}
}

func TestSchemaConstraints(t *testing.T) {
	db, _ := testDB(t)
	ctx := context.Background()
	org, _, err := EnsureOrg(ctx, db, "Acme", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	actor := "0192f0c4-0000-7000-8000-000000000001"
	if _, err := db.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value) VALUES ($1, $2, 'device', 'd1')`, actor, org.ID); err != nil {
		t.Fatal(err)
	}
	insert := func(id string, cw, cw1h, input int64) error {
		_, err := db.Exec(ctx, `INSERT INTO usage_events (event_id, org_id, source, tool, origin, granularity, occurred_at, actor_id,
			input_tokens, cache_write_tokens, cache_write_1h_tokens) VALUES ($1, $2, 'claude_code_local', 'claude_code', 'local', 'turn', now(), $3, $4, $5, $6)`,
			id, org.ID, actor, input, cw, cw1h)
		return err
	}
	if err := insert("ok", 100, 60, 1); err != nil {
		t.Errorf("valid event rejected: %v", err)
	}
	for name, err := range map[string]error{
		"1h above total":  insert("a", 100, 101, 1),
		"negative tokens": insert("b", 0, 0, -1),
	} {
		if err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := db.Exec(ctx, `INSERT INTO people (id, org_id, display_name, primary_email) VALUES
		('0192f0c4-0000-7000-8000-0000000000a1', $1, 'A', 'Dev@Example.com'),
		('0192f0c4-0000-7000-8000-0000000000a2', $1, 'B', 'dev@example.com')`, org.ID); err == nil {
		t.Error("two people with the same email in different case were accepted")
	}
}

func TestEnsureOrg(t *testing.T) {
	db, _ := testDB(t)
	ctx := context.Background()

	first, created, err := EnsureOrg(ctx, db, "Acme", "Africa/Addis_Ababa")
	if err != nil || !created {
		t.Fatalf("first run: created=%v err=%v", created, err)
	}
	// later runs keep the stored org, whatever the environment says now
	again, created, err := EnsureOrg(ctx, db, "Other", "UTC")
	if err != nil || created || again != first {
		t.Fatalf("second run: %+v created=%v err=%v, want %+v", again, created, err, first)
	}

	// servers starting together create exactly one org
	var wg sync.WaitGroup
	ids := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			o, _, err := EnsureOrg(ctx, db, "Acme", "UTC")
			if err != nil {
				t.Error(err)
			}
			ids <- o.ID
		}()
	}
	wg.Wait()
	close(ids)
	for got := range ids {
		if got != first.ID {
			t.Errorf("concurrent EnsureOrg returned %s, want %s", got, first.ID)
		}
	}
	var n int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM orgs`).Scan(&n); err != nil || n != 1 {
		t.Errorf("orgs = %d, err %v", n, err)
	}
}

func TestLatestMigration(t *testing.T) {
	v, err := migrations.Latest()
	if err != nil || v < 1 {
		t.Fatalf("Latest = %d, %v", v, err)
	}
}
