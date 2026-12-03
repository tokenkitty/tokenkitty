package anthropic

import (
	"context"
	"log/slog"
	"os"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/pricing"
	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/importers"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// TestImportCountsOnce is the M3.2 acceptance path: Ana's local Claude Code
// usage and Anthropic's bill for the same day count once, at the vendor's
// price (D6); importing again changes nothing.
func TestImportCountsOnce(t *testing.T) {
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

	// Ana enrolls her laptop with the email the vendor reports (in another case)
	if _, err := st.CreateEnrollCode(ctx, "code", "", 0, time.Hour); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Enroll(ctx, store.EnrollInput{CodeHash: "code", Email: "ana@example.com", TokenHash: "tok"}); err != nil {
		t.Fatal(err)
	}
	dev, err := st.DeviceByTokenHash(ctx, "tok")
	if err != nil {
		t.Fatal(err)
	}
	local := event.UsageEvent{
		EventID: event.LocalID(event.SourceClaudeCodeLocal, "s1", "r1"), Source: event.SourceClaudeCodeLocal, Tool: event.ToolClaudeCode,
		Origin: event.OriginLocal, Granularity: event.GranularityTurn, OccurredAt: time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC),
		SessionID: "s1", Repo: "github.com/acme/api", Model: "claude-sonnet-5", Provider: event.ProviderAnthropic,
		Tokens: event.Tokens{Input: 12000, Output: 3000, CacheRead: 90000}, Requests: 1, BillingMode: event.BillingUnknown, CollectorVersion: "0.0.0-test",
	}
	if _, err := st.Ingest(ctx, dev, []event.UsageEvent{local}); err != nil {
		t.Fatal(err)
	}

	f := &fakeAPI{}
	imp, _ := newImporter(t, f)
	box, _ := auth.NewBox("0123456789abcdef0123456789abcdef")
	svc := &importers.Service{
		Store: st, Box: box, Importers: []importers.Importer{imp}, Logger: slog.New(slog.DiscardHandler),
		Now: func() time.Time { return time.Date(2026, 11, 21, 0, 0, 0, 0, time.UTC) }, Backfill: 2 * 24 * time.Hour,
	}
	if _, err := svc.Configure(ctx, "", "anthropic", nil, importers.Credentials{"api_key": testKey}); err != nil {
		t.Fatal(err)
	}

	res, err := svc.RunNow(ctx, "anthropic")
	if err != nil || res.Ingest.Accepted != 6 {
		t.Fatalf("first import %+v %v", res, err)
	}
	ana := ""
	if err := db.QueryRow(ctx, `SELECT id::text FROM people WHERE primary_email = 'ana@example.com'`).Scan(&ana); err != nil {
		t.Fatal(err)
	}
	day := store.Filter{From: "2026-11-20", To: "2026-11-20", People: []string{ana}}
	sum, err := st.Summary(ctx, day)
	if err != nil {
		t.Fatal(err)
	}
	// Anthropic billed Ana $412.80 for Claude Code that day; her local estimate is replaced, not added
	if sum.CostRealUSD != "412.800000" {
		t.Errorf("Ana's real cost %s, want 412.80", sum.CostRealUSD)
	}
	rows, err := st.Breakdown(ctx, day, store.DimRepo, 10)
	if err != nil || len(rows) != 1 || rows[0].Key != "github.com/acme/api" {
		t.Errorf("the vendor's cost is split by Ana's local repo: %+v %v", rows, err)
	}

	again, err := svc.RunNow(ctx, "anthropic")
	if err != nil || again.Ingest.Accepted != 0 || again.Ingest.Duplicates != 6 {
		t.Errorf("second import %+v %v (want all duplicates)", again, err)
	}
	if sum2, _ := st.Summary(ctx, day); sum2.CostRealUSD != sum.CostRealUSD {
		t.Errorf("total changed on re-import: %s -> %s", sum.CostRealUSD, sum2.CostRealUSD)
	}
}
