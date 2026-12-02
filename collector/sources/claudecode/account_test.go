package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// account builds a .claude.json with the given oauthAccount fields, plus
// canaries in every field the collector must never read.
func account(fields map[string]any) string {
	acct := map[string]any{
		"accountUuid":      "CANARY_ACCOUNT_UUID",
		"emailAddress":     "CANARY_EMAIL@example.com",
		"organizationUuid": "CANARY_ORG_UUID",
		"organizationName": "CANARY_ORG_NAME",
		"displayName":      "CANARY_DISPLAY_NAME",
		"fullName":         "CANARY_FULL_NAME",
	}
	for k, v := range fields {
		acct[k] = v
	}
	b, _ := json.Marshal(map[string]any{
		"oauthAccount":  acct,
		"userID":        "CANARY_USER_ID",
		"primaryApiKey": "CANARY_API_KEY",
		"projects":      map[string]any{"/home/dev/CANARY_PROJECT": map[string]any{"lastCost": 1}},
	})
	return string(b)
}

func TestBillingFrom(t *testing.T) {
	cases := []struct {
		name  string
		file  string
		mode  event.BillingMode
		plan  string
		since string
	}{
		{"pro subscription", account(map[string]any{"billingType": "stripe_subscription", "organizationType": "claude_pro",
			"organizationRateLimitTier": "default_claude_ai", "seatTier": nil, "subscriptionCreatedAt": "2026-03-04T05:06:07.890Z"}),
			event.BillingSubscription, "claude_pro", "2026-03-04T05:06:07.89Z"},
		{"max 20x", account(map[string]any{"billingType": "stripe_subscription", "organizationType": "claude_max",
			"organizationRateLimitTier": "default_claude_max_20x"}), event.BillingSubscription, "claude_max_20x", ""},
		{"max without a tier", account(map[string]any{"billingType": "stripe_subscription", "organizationType": "claude_max"}),
			event.BillingSubscription, "claude_max", ""},
		{"team seat", account(map[string]any{"billingType": "stripe_subscription", "organizationType": "claude_team", "seatTier": "premium"}),
			event.BillingSeat, "claude_team_premium", ""},
		{"enterprise without a seat tier", account(map[string]any{"organizationType": "claude_enterprise"}), event.BillingSeat, "claude_enterprise", ""},
		{"subscription with an odd plan name", account(map[string]any{"billingType": "apple_subscription", "organizationType": "Claude Pro!"}),
			event.BillingSubscription, "", ""},
		{"not a subscription", account(map[string]any{"billingType": "prepaid_credits", "organizationType": "claude_pro"}), "", "", ""},
		{"no oauth account (API key)", `{"primaryApiKey":"CANARY_API_KEY","userID":"x"}`, "", "", ""},
		{"bad start date is ignored", account(map[string]any{"billingType": "stripe_subscription", "organizationType": "claude_pro",
			"subscriptionCreatedAt": "last week"}), event.BillingSubscription, "claude_pro", ""},
		{"not json", `{"oauthAccount":`, "", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), ".claude.json")
			if err := os.WriteFile(path, []byte(tc.file), 0o600); err != nil {
				t.Fatal(err)
			}
			b := readBilling(path)
			since := ""
			if !b.since.IsZero() {
				since = b.since.Format(time.RFC3339Nano)
			}
			if b.mode != tc.mode || b.plan != tc.plan || since != tc.since {
				t.Errorf("got mode=%q plan=%q since=%q, want %q %q %q", b.mode, b.plan, since, tc.mode, tc.plan, tc.since)
			}
		})
	}
	if b := readBilling(filepath.Join(t.TempDir(), "missing.json")); b != (billing{}) {
		t.Errorf("missing file: %+v", b)
	}
}

// copyTree copies the fixture logs, so a test can add a .claude.json next to them.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

// TestPlanApplied: usage after the plan started is subscription usage with the
// plan's name; earlier usage stays unknown; nothing else from the file leaks.
func TestPlanApplied(t *testing.T) {
	root := t.TempDir()
	copyTree(t, fixtureRoot, root)
	file := account(map[string]any{"billingType": "stripe_subscription", "organizationType": "claude_pro",
		"subscriptionCreatedAt": "2026-11-27T08:30:00Z"})
	if err := os.WriteFile(filepath.Join(root, ".claude.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}

	events := readAll(t, testSource(), fixtureEnv(root))
	if len(events) != 5 {
		t.Fatalf("%d events", len(events))
	}
	for _, e := range events {
		after := !e.OccurredAt.Before(time.Date(2026, 11, 27, 8, 30, 0, 0, time.UTC))
		if after && (e.BillingMode != event.BillingSubscription || e.Plan != "claude_pro") {
			t.Errorf("%s: billing %q plan %q, want subscription claude_pro", e.OccurredAt, e.BillingMode, e.Plan)
		}
		if !after && (e.BillingMode != event.BillingUnknown || e.Plan != "") {
			t.Errorf("%s (before the plan): billing %q plan %q, want unknown", e.OccurredAt, e.BillingMode, e.Plan)
		}
		if err := e.Validate(); err != nil {
			t.Errorf("invalid event: %v", err)
		}
	}
	out, _ := json.Marshal(events)
	if strings.Contains(string(out), "CANARY") {
		t.Errorf("account file content leaked into events: %s", out)
	}
}

// TestPlanFromHome: without CLAUDE_CONFIG_DIR the account file is ~/.claude.json.
func TestPlanFromHome(t *testing.T) {
	home := t.TempDir()
	copyTree(t, fixtureRoot, filepath.Join(home, ".claude"))
	file := account(map[string]any{"billingType": "stripe_subscription", "organizationType": "claude_pro"})
	if err := os.WriteFile(filepath.Join(home, ".claude.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	env := sources.Env{Home: home, Getenv: func(string) string { return "" }}
	for _, e := range readAll(t, testSource(), env) {
		if e.Plan != "claude_pro" {
			t.Errorf("%s: plan %q", e.OccurredAt, e.Plan)
		}
	}
}
