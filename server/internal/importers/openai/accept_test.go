package openai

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

// TestImportCountsOnce is the M3.6 acceptance path: Ana's local Codex usage
// and OpenAI's bill on her Codex key for the same day count once, at OpenAI's
// price (D6); her usage on another key is added as tool other; importing again
// changes nothing.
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
	if _, err := st.CreateEnrollCode(ctx, "code", "", 0, time.Hour); err != nil {
		t.Fatal(err)
	}
	enr, err := st.Enroll(ctx, store.EnrollInput{CodeHash: "code", Email: "ana@example.com", TokenHash: "tok"})
	if err != nil {
		t.Fatal(err)
	}
	dev, _ := st.DeviceByTokenHash(ctx, "tok")
	local := event.UsageEvent{
		EventID: event.LocalID(event.SourceCodexLocal, "s1", "r1"), Source: event.SourceCodexLocal, Tool: event.ToolCodex,
		Origin: event.OriginLocal, Granularity: event.GranularityTurn, OccurredAt: time.Date(2026, 11, 20, 14, 0, 0, 0, time.UTC),
		SessionID: "s1", Repo: "github.com/acme/api", Model: "gpt-5.4", Provider: event.ProviderOpenAI,
		Tokens: event.Tokens{Input: 100000, Output: 10000, CacheRead: 50000}, Requests: 1, BillingMode: event.BillingUnknown, CollectorVersion: "0.0.0-test",
	}
	if _, err := st.Ingest(ctx, dev, []event.UsageEvent{local}); err != nil {
		t.Fatal(err)
	}

	imp, _ := newImporter(t, &fakeAPI{})
	box, _ := auth.NewBox("0123456789abcdef0123456789abcdef")
	svc := &importers.Service{
		Store: st, Box: box, Importers: []importers.Importer{imp}, Logger: slog.New(slog.DiscardHandler),
		Now: func() time.Time { return time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC) }, Backfill: 2 * 24 * time.Hour,
	}
	if _, err := svc.Configure(ctx, "", "openai", nil, creds); err != nil {
		t.Fatal(err)
	}
	res, err := svc.RunNow(ctx, "openai")
	if err != nil || res.Ingest.Accepted != 4 {
		t.Fatalf("import %+v %v", res, err)
	}

	day := store.Filter{From: "2026-11-20", To: "2026-11-20", People: []string{enr.PersonID}}
	codex := day
	codex.Tools = []string{"codex"}
	if sum, _ := st.Summary(ctx, codex); sum.CostRealUSD != "0.412500" {
		t.Errorf("Ana's Codex cost %s, want 0.4125 (OpenAI's bill replaces the local estimate)", sum.CostRealUSD)
	}
	if rows, _ := st.Breakdown(ctx, codex, store.DimRepo, 10); len(rows) != 1 || rows[0].Key != "github.com/acme/api" {
		t.Errorf("the bill is split by Ana's local repo: %+v", rows)
	}
	if sum, _ := st.Summary(ctx, day); sum.CostRealUSD != "0.417500" {
		t.Errorf("Ana's total %s, want 0.4175 (Codex 0.4125 + her other key 0.005)", sum.CostRealUSD)
	}
	again, err := svc.RunNow(ctx, "openai")
	if err != nil || again.Ingest.Accepted != 0 || again.Ingest.Duplicates != 4 {
		t.Errorf("second import %+v %v", again, err)
	}
}
