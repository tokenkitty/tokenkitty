package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/pricing"
)

func ev(at string, model, repo string, tok event.Tokens) event.UsageEvent {
	t, err := time.Parse(time.RFC3339, at)
	if err != nil {
		panic(err)
	}
	return event.UsageEvent{OccurredAt: t, Model: model, Repo: repo, Tokens: tok}
}

func TestBuild(t *testing.T) {
	nairobi := time.FixedZone("EAT", 3*3600)
	events := []event.UsageEvent{
		// 23:30 UTC on the 26th is 02:30 on the 27th in UTC+3
		ev("2026-11-26T23:30:00Z", "claude-opus-5-5", "github.com/acme/api", event.Tokens{Output: 1000}),
		ev("2026-11-27T10:00:00Z", "claude-opus-5-5", "github.com/acme/api", event.Tokens{Output: 1000}),
		ev("2026-11-27T11:00:00Z", "claude-sonnet-5", "", event.Tokens{Input: 1_000_000}),
		ev("2026-11-27T12:00:00Z", "mystery-model", "github.com/acme/api", event.Tokens{Input: 500}),
		ev("2026-11-28T09:00:00Z", "claude-haiku-4-5-20251001", "github.com/acme/web", event.Tokens{Input: 1_000_000}),
	}
	r := Build(events, pricing.Default(), nairobi)

	if len(r.Rows) != 4 {
		t.Fatalf("got %d rows, want 4: %+v", len(r.Rows), r.Rows)
	}
	first := r.Rows[0]
	// day 27: sonnet $2.00 sorts before opus 2 calls at $0.02 each
	if first.Day != "2026-11-27" || first.Model != "claude-sonnet-5" || first.Cost != 2_000_000 {
		t.Errorf("first row = %+v", first)
	}
	opus := r.Rows[1]
	if opus.Model != "claude-opus-5-5" || opus.Calls != 2 || opus.Cost != 40_000 || opus.Tokens.Output != 2000 {
		t.Errorf("opus row = %+v", opus)
	}
	mystery := r.Rows[2]
	if mystery.Unpriced != 1 || mystery.Cost != 0 {
		t.Errorf("unpriced row = %+v", mystery)
	}
	if r.Rows[3].Day != "2026-11-28" || r.Rows[3].Cost != 1_000_000 {
		t.Errorf("last row = %+v", r.Rows[3])
	}

	if r.Total.Calls != 5 || r.Total.Cost != 3_040_000 || r.Total.Unpriced != 1 || r.Total.Tokens.Input != 2_000_500 {
		t.Errorf("total = %+v", r.Total)
	}
	if len(r.UnpricedModels) != 1 || r.UnpricedModels[0] != "mystery-model" {
		t.Errorf("unpriced models = %v", r.UnpricedModels)
	}
}

func TestRender(t *testing.T) {
	events := []event.UsageEvent{
		ev("2026-11-27T10:00:00Z", "claude-opus-5-5", "github.com/acme/api", event.Tokens{Input: 3, Output: 150, CacheRead: 10_000, CacheWrite: 2000, CacheWrite1h: 2000}),
		ev("2026-11-27T11:00:00Z", "mystery-model", "", event.Tokens{Input: 1_234_567}),
	}
	var buf bytes.Buffer
	if err := Build(events, pricing.Default(), time.UTC).Render(&buf); err != nil {
		t.Fatal(err)
	}
	want := `DAY         MODEL            REPO                 CALLS      INPUT  OUTPUT  CACHE WRITE  CACHE READ  EST. COST
2026-11-27  claude-opus-5-5  github.com/acme/api      1          3     150        2,000      10,000      $0.02
2026-11-27  mystery-model    -                        1  1,234,567       0            0           0   unpriced
TOTAL                                                 2  1,234,570     150        2,000      10,000     $0.02*

Estimated at API list prices (prices: snapshot ` + pricing.Default().Snapshot + `). On a subscription plan this is
the API-equivalent value, not what you pay.
No price for: mystery-model. Their calls are not included in the cost.
`
	if got := buf.String(); got != want {
		t.Errorf("Render mismatch\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestRenderEmpty(t *testing.T) {
	var buf bytes.Buffer
	if err := Build(nil, pricing.Default(), time.UTC).Render(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "No usage found") {
		t.Errorf("got %q", buf.String())
	}
}

func TestFormatting(t *testing.T) {
	counts := map[int64]string{0: "0", 7: "7", 999: "999", 1000: "1,000", 1_234_567: "1,234,567", 6_323_651_327: "6,323,651,327"}
	for n, want := range counts {
		if got := count(n); got != want {
			t.Errorf("count(%d) = %q, want %q", n, got, want)
		}
	}
	costs := []struct {
		row  Row
		want string
	}{
		{Row{Calls: 1, Cost: 0}, "$0.00"},
		{Row{Calls: 1, Cost: 4_999}, "$0.00"},
		{Row{Calls: 1, Cost: 5_000}, "$0.01"},
		{Row{Calls: 1, Cost: 1_234_567_890}, "$1,234.57"},
		{Row{Calls: 2, Cost: 10_000, Unpriced: 1}, "$0.01*"},
		{Row{Calls: 2, Unpriced: 2}, "unpriced"},
	}
	for _, tt := range costs {
		if got := cost(tt.row); got != tt.want {
			t.Errorf("cost(%+v) = %q, want %q", tt.row, got, tt.want)
		}
	}
}
