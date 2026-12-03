package copilot

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pricing"
	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/importers"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// TestImport is the M3.4 acceptance path against Postgres: the organization's
// Copilot total is counted once (users plus what is left over), a seat holder
// with a public email links to their person, and importing again changes nothing.
func TestImport(t *testing.T) {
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
	defer db.Close()
	org, _, err := store.EnsureOrg(ctx, db, "Acme", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	st := store.New(db, org.ID, pricing.Default())
	name, email := "Ana", "ana@example.com"
	ana, err := st.CreatePerson(ctx, "", store.PersonInput{DisplayName: &name, PrimaryEmail: &email})
	if err != nil {
		t.Fatal(err)
	}

	imp, _ := newImporter(t, &fakeAPI{})
	box, _ := auth.NewBox("0123456789abcdef0123456789abcdef")
	svc := &importers.Service{
		Store: st, Box: box, Importers: []importers.Importer{imp}, Logger: slog.New(slog.DiscardHandler),
		Now: func() time.Time { return time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC) }, Backfill: 2 * 24 * time.Hour,
	}
	if _, err := svc.Configure(ctx, "", "copilot", nil, creds); err != nil {
		t.Fatal(err)
	}
	res, err := svc.RunNow(ctx, "copilot")
	if err != nil || res.Ingest.Accepted != 4 {
		t.Fatalf("import %+v %v", res, err)
	}

	day := store.Filter{From: "2026-11-20", To: "2026-11-20", Tools: []string{"copilot"}}
	all, _ := st.Summary(ctx, day)
	if all.CostRealUSD != "4.750000" {
		t.Errorf("organization total %s, want 4.75 (3.50 + 1.25, counted once)", all.CostRealUSD)
	}
	day.People = []string{ana.ID}
	if mine, _ := st.Summary(ctx, day); mine.CostRealUSD != "2.000000" {
		t.Errorf("Ana %s, want 2.00 (linked by her public email)", mine.CostRealUSD)
	}
	again, err := svc.RunNow(ctx, "copilot")
	if err != nil || again.Ingest.Accepted != 0 || again.Ingest.Duplicates != 4 {
		t.Errorf("second import %+v %v", again, err)
	}
}
