package pricing

import (
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
)

func TestDefaultTable(t *testing.T) {
	tbl := Default()
	if tbl.Snapshot == "" {
		t.Fatal("no snapshot date")
	}
	// every model seen in real Claude Code logs during testing
	for _, m := range []string{
		"claude-opus-5-5", "claude-opus-5", "claude-opus-4-8", "claude-opus-4-7", "claude-opus-4-6",
		"claude-sonnet-5-5", "claude-sonnet-5", "claude-haiku-5-5", "claude-haiku-4-5-20251001",
		// every model seen in real Codex logs during testing
		"gpt-5.4", "gpt-5.4-mini", "gpt-5.5", "gpt-5.6-sol", "gpt-5.6-luna", "gpt-5.6-terra", "gpt-6-sol", "gpt-6-luna", "gpt-6.1-sol",
	} {
		if !tbl.Has(m) {
			t.Errorf("no price for %s", m)
		}
	}
}

func TestNormalizeModel(t *testing.T) {
	tests := []struct{ in, want string }{
		{"claude-opus-5-5", "claude-opus-5-5"},
		{"Claude-Opus-5-5", "claude-opus-5-5"},
		{"claude-haiku-4-5-20251001", "claude-haiku-4-5"},
		{"claude-opus-4-20250514", "claude-opus-4"},
		{"claude-opus-4-5@20251101", "claude-opus-4-5"},
		{"anthropic.claude-sonnet-4-5-20250929-v1:0", "claude-sonnet-4-5"},
		{"us.anthropic.claude-opus-4-1-20250805-v1:0", "claude-opus-4-1"},
		{"anthropic.claude-opus-5-5", "claude-opus-5-5"},
		{"gpt-5-codex", "gpt-5-codex"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := NormalizeModel(tt.in); got != tt.want {
			t.Errorf("NormalizeModel(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestEstimate(t *testing.T) {
	tbl := Default()
	at := time.Date(2026, 11, 30, 0, 0, 0, 0, time.UTC)
	tests := []struct {
		name  string
		model string
		tok   event.Tokens
		want  event.Money // micro-dollars
	}{
		{"opus 5.5 one million input", "claude-opus-5-5", event.Tokens{Input: 1_000_000}, 4_000_000},
		{"opus 5.5 output", "claude-opus-5-5", event.Tokens{Output: 1000}, 20_000},
		// 2,000 1h writes at $8 + 10,000 reads at $0.20 + 3 input at $4 + 150 output at $20
		{"opus 5.5 turn", "claude-opus-5-5", event.Tokens{Input: 3, Output: 150, CacheRead: 10_000, CacheWrite: 2000, CacheWrite1h: 2000}, 16_000 + 2000 + 12 + 3000},
		// 300 5m writes at $2.50 + 12,000 reads at $0.20 + 5 input at $2 + 80 output at $10
		{"sonnet 5 5m writes", "claude-sonnet-5", event.Tokens{Input: 5, Output: 80, CacheRead: 12_000, CacheWrite: 300}, 750 + 2400 + 10 + 800},
		{"split 5m and 1h writes", "claude-opus-5-5", event.Tokens{CacheWrite: 1000, CacheWrite1h: 400}, 600*5 + 400*8},
		{"reasoning is not extra", "claude-opus-5-5", event.Tokens{Output: 1000, Reasoning: 900}, 20_000},
		{"1h above total is capped", "claude-opus-5-5", event.Tokens{CacheWrite: 0, CacheWrite1h: 212}, 0},
		{"dated id", "claude-haiku-4-5-20251001", event.Tokens{Input: 1_000_000}, 1_000_000},
		// Haiku 5.5: 0.1 micro-dollars rounds down, 0.5 rounds up
		{"rounds down", "claude-haiku-5-5", event.Tokens{Input: 1}, 0},
		{"rounds half up", "claude-haiku-5-5", event.Tokens{Input: 5}, 1},
		// prompt 50k + 40k = 90k <= 100k: base prices $0.10 / $0.01
		{"haiku 5.5 short prompt", "claude-haiku-5-5", event.Tokens{Input: 50_000, CacheRead: 40_000}, 5000 + 400},
		// prompt 50k + 60k = 110k > 100k: long prices $0.50 / $0.05
		{"haiku 5.5 long prompt", "claude-haiku-5-5", event.Tokens{Input: 50_000, CacheRead: 60_000}, 25_000 + 3000},
		{"haiku 5.5 exactly at threshold", "claude-haiku-5-5", event.Tokens{Input: 100_000}, 10_000},
		// gpt-5.4: 200K uncached + 70K cached = 270K <= 272K: $2.50 / $0.25 per MTok
		{"gpt-5.4 short prompt", "gpt-5.4", event.Tokens{Input: 200_000, CacheRead: 70_000, Output: 1000}, 500_000 + 17_500 + 15_000},
		// 200K + 80K = 280K > 272K: long-context $5 / $0.50 / $22.50
		{"gpt-5.4 long prompt", "gpt-5.4", event.Tokens{Input: 200_000, CacheRead: 80_000, Output: 1000}, 1_000_000 + 40_000 + 22_500},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tbl.Estimate(tt.model, at, tt.tok)
			if !ok {
				t.Fatalf("no price for %s", tt.model)
			}
			if got != tt.want {
				t.Errorf("Estimate = %s, want %s", got, tt.want)
			}
		})
	}

	if _, ok := tbl.Estimate("gpt-oss:120b-cloud", at, event.Tokens{Input: 10}); ok {
		t.Error("unknown model was priced")
	}
}

const datedYAML = `snapshot: "2026-11-30"
models:
  - model: test-model
    provider: other
    prices:
      - {input: "1", output: "2", cache_write_5m: "1.25", cache_write_1h: "2", cache_read: "0.10"}
      - {effective_from: "2026-09-01", input: "3", output: "6", cache_write_5m: "3.75", cache_write_1h: "6", cache_read: "0.30"}
`

func TestEffectiveDates(t *testing.T) {
	tbl, err := Parse([]byte(datedYAML))
	if err != nil {
		t.Fatal(err)
	}
	tok := event.Tokens{Input: 1_000_000}
	tests := []struct {
		at   time.Time
		want event.Money
	}{
		{time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), 1_000_000},
		{time.Date(2026, 8, 31, 23, 59, 59, 0, time.UTC), 1_000_000},
		{time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC), 3_000_000},
		{time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), 3_000_000},
	}
	for _, tt := range tests {
		if got, _ := tbl.Estimate("test-model", tt.at, tok); got != tt.want {
			t.Errorf("at %s: %s, want %s", tt.at.Format(time.DateOnly), got, tt.want)
		}
	}
}

func TestParseRejects(t *testing.T) {
	price := `{input: "1", output: "2", cache_write_5m: "1.25", cache_write_1h: "2", cache_read: "0.10"}`
	tests := []struct {
		name string
		doc  string
		want string
	}{
		{"unknown key", `snapshot: "2026-11-30"` + "\nmodels: [{model: m, provider: p, color: red, prices: [" + price + "]}]", "color"},
		{"no snapshot", "models: [{model: m, provider: p, prices: [" + price + "]}]", "snapshot"},
		{"too many decimals", `snapshot: "2026-11-30"` + "\nmodels: [{model: m, provider: p, prices: [{input: \"1.1234567\", output: \"2\", cache_write_5m: \"1\", cache_write_1h: \"2\", cache_read: \"0.1\"}]}]", "decimals"},
		{"missing price", `snapshot: "2026-11-30"` + "\nmodels: [{model: m, provider: p, prices: [{input: \"1\"}]}]", "output"},
		{"uppercase model", `snapshot: "2026-11-30"` + "\nmodels: [{model: Big-Model, provider: p, prices: [" + price + "]}]", "lowercase base ID"},
		{"dated model", `snapshot: "2026-11-30"` + "\nmodels: [{model: m-20250101, provider: p, prices: [" + price + "]}]", "lowercase base ID"},
		{"duplicate model", `snapshot: "2026-11-30"` + "\nmodels: [{model: m, provider: p, prices: [" + price + "]}, {model: m, provider: p, prices: [" + price + "]}]", "twice"},
		{"no prices", `snapshot: "2026-11-30"` + "\nmodels: [{model: m, provider: p, prices: []}]", "no prices"},
		{"second undated", `snapshot: "2026-11-30"` + "\nmodels: [{model: m, provider: p, prices: [" + price + ", " + price + "]}]", "effective_from"},
		{"long context without threshold", `snapshot: "2026-11-30"` + "\nmodels: [{model: m, provider: p, prices: [{input: \"1\", output: \"2\", cache_write_5m: \"1\", cache_write_1h: \"2\", cache_read: \"0.1\", long_context: {input: \"2\", output: \"4\", cache_write_5m: \"2\", cache_write_1h: \"4\", cache_read: \"0.2\"}}]}]", "threshold"},
		{"no models", `snapshot: "2026-11-30"` + "\nmodels: []", "no models"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.doc))
			if err == nil {
				t.Fatal("Parse accepted an invalid document")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not mention %q", err, tt.want)
			}
		})
	}
}

func TestPlans(t *testing.T) {
	tab := Default()
	want := map[string]string{"claude_pro": "20.000000", "claude_team_premium": "125.000000", "chatgpt_plus": "20.000000", "chatgpt_free": "0.000000"}
	got := map[string]string{}
	for _, p := range tab.Plans {
		if !strings.HasPrefix(p.Source, "https://") {
			t.Errorf("%s: source %q", p.Name, p.Source)
		}
		got[p.Name] = p.MonthlyUSD.String()
	}
	for name, price := range want {
		if got[name] != price {
			t.Errorf("%s = %q, want %q", name, got[name], price)
		}
	}
	for _, unpriced := range []string{"chatgpt_pro", "claude_enterprise", "chatgpt_enterprise"} {
		if _, ok := got[unpriced]; ok {
			t.Errorf("%s has a price, but its price cannot be known from the plan name", unpriced)
		}
	}
}

func TestPlansRejects(t *testing.T) {
	model := `snapshot: "2026-11-30"` + "\nmodels: [{model: m, provider: p, prices: [{input: \"1\", output: \"2\", cache_write_5m: \"1\", cache_write_1h: \"2\", cache_read: \"0.1\"}]}]\n"
	tests := []struct{ name, plans, want string }{
		{"bad name", `plans: [{plan: "Claude Pro", monthly_usd: "20", source: https://x.example}]`, "invalid name"},
		{"negative price", `plans: [{plan: claude_pro, monthly_usd: "-1", source: https://x.example}]`, "monthly_usd"},
		{"no source", `plans: [{plan: claude_pro, monthly_usd: "20"}]`, "source"},
		{"bad date", `plans: [{plan: claude_pro, monthly_usd: "20", effective_from: soon, source: https://x.example}]`, "effective_from"},
		{"duplicate", `plans: [{plan: claude_pro, monthly_usd: "20", source: https://x.example}, {plan: claude_pro, monthly_usd: "17", source: https://x.example}]`, "twice"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(model + tt.plans))
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %v, want it to mention %q", err, tt.want)
			}
		})
	}
}
