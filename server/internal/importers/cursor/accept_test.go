package cursor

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

// TestImport is the M3.3 acceptance path against Postgres: rows link to the
// person with the same email, seat-covered usage is API-equivalent value, and
// importing again changes nothing.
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
	dev, err := st.CreatePerson(ctx, "", store.PersonInput{DisplayName: strp("Dev"), PrimaryEmail: strp("developer@company.com")})
	if err != nil {
		t.Fatal(err)
	}

	imp, _ := newImporter(t, &fakeAPI{})
	box, _ := auth.NewBox("0123456789abcdef0123456789abcdef")
	svc := &importers.Service{
		Store: st, Box: box, Importers: []importers.Importer{imp}, Logger: slog.New(slog.DiscardHandler),
		Now: func() time.Time { return time.Date(2025, 11, 21, 0, 0, 0, 0, time.UTC) }, Backfill: 24 * time.Hour,
	}
	if _, err := svc.Configure(ctx, "", "cursor", nil, importers.Credentials{"api_key": testKey}); err != nil {
		t.Fatal(err)
	}
	res, err := svc.RunNow(ctx, "cursor")
	if err != nil || res.Ingest.Accepted != 6 {
		t.Fatalf("import %+v %v", res, err)
	}

	day := store.Filter{From: "2025-11-20", To: "2025-11-20"}
	all, err := st.Summary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}
	// real: 0.213623 + 0.015 + 0.03 + 0.021235 + 0; the Business-seat row (0.08) is API-equivalent
	if all.CostRealUSD != "0.279858" || all.CostAPIEquivalentUSD != "0.080000" {
		t.Errorf("real %s, equivalent %s", all.CostRealUSD, all.CostAPIEquivalentUSD)
	}
	day.People = []string{dev.ID}
	mine, _ := st.Summary(ctx, day)
	if mine.CostRealUSD != "0.228623" { // Dev's two requests plus the credit-paid one ($0)
		t.Errorf("Dev's real cost %s, want 0.228623 (linked by email)", mine.CostRealUSD)
	}

	again, err := svc.RunNow(ctx, "cursor")
	if err != nil || again.Ingest.Accepted != 0 || again.Ingest.Duplicates != 6 {
		t.Errorf("second import %+v %v", again, err)
	}
}

func strp(s string) *string { return &s }
