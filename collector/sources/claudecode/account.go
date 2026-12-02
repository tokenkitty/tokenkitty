package claudecode

import (
	"encoding/json"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// billing is how the signed-in Claude Code account pays for usage: a
// subscription or seat plan, from Since on. The zero value means unknown (an
// API key, a cloud provider, or no account information).
type billing struct {
	mode  event.BillingMode // "" means unknown
	plan  string
	since time.Time // zero means from the start
}

// accountFile is the only part of Claude Code's .claude.json ever decoded.
// The file also holds the account's email, name and IDs, project history and
// settings; none of those are in this struct, so the decoder skips them and
// they are never stored or sent (D43).
type accountFile struct {
	OAuthAccount *struct {
		BillingType               *string `json:"billingType"`
		OrganizationType          *string `json:"organizationType"`
		OrganizationRateLimitTier *string `json:"organizationRateLimitTier"`
		SeatTier                  *string `json:"seatTier"`
		SubscriptionCreatedAt     *string `json:"subscriptionCreatedAt"`
	} `json:"oauthAccount"`
}

// maxAccountFile bounds the read: the file grows with project history.
const maxAccountFile = 64 << 20

// maxTier finds the Max plan size in a rate limit tier such as
// "default_claude_max_20x".
var maxTier = regexp.MustCompile(`max_(\d{1,3}x)$`)

// readBilling reads how the account signed in to Claude Code pays. Any
// problem (no file, unreadable, unexpected values) gives unknown billing.
func readBilling(path string) billing {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() || info.Size() > maxAccountFile {
		return billing{}
	}
	b, err := os.ReadFile(path) // #nosec G304 -- Claude Code's own config file
	if err != nil {
		return billing{}
	}
	var f accountFile
	if err := json.Unmarshal(b, &f); err != nil {
		slog.Debug("skip claude code account file", "reason", "not valid JSON")
		return billing{}
	}
	return billingFrom(f)
}

func billingFrom(f accountFile) billing {
	a := f.OAuthAccount
	if a == nil {
		return billing{} // signed in with an API key or a cloud provider, or not at all
	}
	str := func(p *string) string {
		if p == nil {
			return ""
		}
		return strings.ToLower(strings.TrimSpace(*p))
	}
	org, seat := str(a.OrganizationType), str(a.SeatTier)

	var out billing
	switch {
	case org == "claude_team" || org == "claude_enterprise":
		out.mode, out.plan = event.BillingSeat, org
		if seat != "" {
			out.plan = org + "_" + seat
		}
	case strings.Contains(str(a.BillingType), "subscription"):
		out.mode, out.plan = event.BillingSubscription, org
		if org == "claude_max" {
			if m := maxTier.FindStringSubmatch(str(a.OrganizationRateLimitTier)); m != nil {
				out.plan = "claude_max_" + m[1]
			}
		}
	default:
		return billing{}
	}
	if event.CheckPlan(out.plan) != nil {
		out.plan = "" // an unexpected value: keep the billing mode, drop the name
	}
	if a.SubscriptionCreatedAt != nil {
		if t, err := time.Parse(time.RFC3339Nano, *a.SubscriptionCreatedAt); err == nil {
			out.since = t.UTC()
		}
	}
	return out
}

// apply sets an event's billing mode and plan when the plan covers its time.
// Usage from before the plan started stays unknown.
func (b billing) apply(e *event.UsageEvent) {
	if b.mode == "" || (!b.since.IsZero() && e.OccurredAt.Before(b.since)) {
		return
	}
	e.BillingMode, e.Plan = b.mode, b.plan
}
