// Package anthropic imports usage and cost from Anthropic's Usage and Cost
// Analytics API (M3.2, D50).
//
// API verified against the docs on 2026-12-03 (beta
// analytics-usage-cost-2026-08-24, anthropic-version 2026-10-21); not yet
// against a live organization. It reads
//
//	GET /v1/organizations/analytics/usage  tokens and requests
//	GET /v1/organizations/analytics/cost   USD, in fractional cents
//
// grouped by actor, product and model in one-hour buckets, and joins the two
// into one event per hour, actor, product and model. Claude Code usage
// (product claude_code) becomes tool claude_code, so it reconciles with local
// Claude Code logs (D6); every other product becomes tool other.
package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/server/internal/importers"
)

const (
	defaultBaseURL = "https://api.anthropic.com"
	apiVersion     = "2026-10-21"
	betaHeader     = "analytics-usage-cost-2026-08-24"
	maxSpan        = 31 * 24 * time.Hour // the API's longest range per request
	pageSize       = 1000
	maxBody        = 32 << 20
	maxAttempts    = 4
)

// earliest is the first moment the API reports (and it reports at most the last 365 days).
var earliest = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// Importer reads one organization's usage with an Admin API key, or a
// Claude Enterprise key with the read:analytics scope.
type Importer struct {
	Version string       // for the User-Agent
	BaseURL string       // default https://api.anthropic.com; tests point it at a fake
	Client  *http.Client // default with a 60 s timeout
	Sleep   func(time.Duration)
	Now     func() time.Time
}

var _ importers.Importer = (*Importer)(nil)

func (i *Importer) Name() string  { return "anthropic" }
func (i *Importer) Label() string { return "Anthropic (Claude Console or Claude Enterprise)" }

func (i *Importer) Fields() []importers.Field {
	return []importers.Field{{
		Name: "api_key", Label: "Admin API key", Secret: true, Required: true,
		Help: "A Claude Console Admin API key (sk-ant-admin01-…), or for Claude Enterprise a key with the read:analytics scope. Only an organization admin can create one.",
	}}
}

// Test makes one cheap usage request for the last day.
func (i *Importer) Test(ctx context.Context, c importers.Credentials) error {
	now := i.now().UTC().Truncate(time.Hour)
	q := url.Values{"starting_at": {now.Add(-24 * time.Hour).Format(time.RFC3339)}, "ending_at": {now.Format(time.RFC3339)}, "limit": {"1"}}
	var page usagePage
	return i.get(ctx, c, "/v1/organizations/analytics/usage", q, &page)
}

// Fetch returns hourly events from from to to.
func (i *Importer) Fetch(ctx context.Context, c importers.Credentials, from, to time.Time) ([]event.ImportedEvent, error) {
	from, to = from.UTC().Truncate(time.Hour), to.UTC().Truncate(time.Hour)
	if floor := i.now().UTC().Add(-365 * 24 * time.Hour).Truncate(time.Hour).Add(time.Hour); from.Before(floor) {
		from = floor
	}
	if from.Before(earliest) {
		from = earliest
	}
	var out []event.ImportedEvent
	for start := from; start.Before(to); start = start.Add(maxSpan) {
		end := start.Add(maxSpan)
		if end.After(to) {
			end = to
		}
		evs, err := i.fetchSpan(ctx, c, start, end)
		if err != nil {
			return nil, err
		}
		out = append(out, evs...)
	}
	return out, nil
}

// rowKey identifies one hour, actor, product and model.
type rowKey struct {
	hour                  time.Time
	actor, product, model string
}

type joined struct {
	actor   event.Actor
	usage   *usage
	cost    *event.Money
	product string
	model   string
}

func (i *Importer) fetchSpan(ctx context.Context, c importers.Credentials, from, to time.Time) ([]event.ImportedEvent, error) {
	q := func() url.Values {
		return url.Values{
			"starting_at":       {from.Format(time.RFC3339)},
			"ending_at":         {to.Format(time.RFC3339)},
			"time_bucket_width": {"1h"},
			"group_by[]":        {"actor", "product", "model"},
			"order_by":          {"time"},
			"order":             {"asc"},
			"limit":             {strconv.Itoa(pageSize)},
		}
	}
	rows := map[rowKey]*joined{}
	var order []rowKey
	add := func(r row) *joined {
		hour, err := time.Parse(time.RFC3339, r.StartingAt)
		if err != nil {
			return nil
		}
		actor, ref := actorOf(r.Group.Actor)
		k := rowKey{hour.UTC(), ref, str(r.Group.Product), strings.ToLower(str(r.Group.Model))}
		j := rows[k]
		if j == nil {
			j = &joined{actor: actor, product: k.product, model: k.model}
			rows[k] = j
			order = append(order, k)
		}
		return j
	}

	var up usagePage
	for page := ""; ; page = up.NextPage {
		v := q()
		if page != "" {
			v.Set("page", page)
		}
		up = usagePage{}
		if err := i.get(ctx, c, "/v1/organizations/analytics/usage", v, &up); err != nil {
			return nil, err
		}
		for _, r := range up.Data {
			if j := add(r.row); j != nil && r.Usage != nil {
				u := *r.Usage
				if j.usage != nil {
					u = j.usage.plus(u)
				}
				j.usage = &u
			}
		}
		if !up.HasMore || up.NextPage == "" {
			break
		}
	}

	var cp costPage
	for page := ""; ; page = cp.NextPage {
		v := q()
		if page != "" {
			v.Set("page", page)
		}
		cp = costPage{}
		if err := i.get(ctx, c, "/v1/organizations/analytics/cost", v, &cp); err != nil {
			return nil, err
		}
		for _, r := range cp.Data {
			j := add(r.row)
			if j == nil || r.Cost == nil || !strings.EqualFold(r.Cost.Currency, "USD") {
				continue
			}
			m, err := centsToMoney(r.Cost.Amount)
			if err != nil {
				return nil, fmt.Errorf("anthropic: cost amount %q: %w", r.Cost.Amount, err)
			}
			if j.cost != nil {
				m += *j.cost
			}
			j.cost = &m
		}
		if !cp.HasMore || cp.NextPage == "" {
			break
		}
	}

	out := make([]event.ImportedEvent, 0, len(order))
	for _, k := range order {
		j := rows[k]
		out = append(out, toEvent(k, j))
	}
	return out, nil
}

func toEvent(k rowKey, j *joined) event.ImportedEvent {
	tool := event.ToolOther
	if j.product == "claude_code" {
		tool = event.ToolClaudeCode
	}
	e := event.ImportedEvent{
		UsageEvent: event.UsageEvent{
			EventID:         event.HourlyID(event.SourceAnthropicAPI, k.actor, k.hour, k.product, k.model),
			Source:          event.SourceAnthropicAPI,
			Tool:            tool,
			Origin:          event.OriginAPI,
			Granularity:     event.GranularityHourly,
			OccurredAt:      k.hour,
			Model:           j.model,
			Provider:        event.ProviderAnthropic,
			BillingMode:     event.BillingAPI,
			CostReportedUSD: j.cost, // nil when the cost report has no row yet: the server estimates
		},
		Actor: j.actor,
	}
	if u := j.usage; u != nil {
		e.Tokens = event.Tokens{
			Input:        max(u.UncachedInput, 0),
			Output:       max(u.Output, 0),
			CacheRead:    max(u.CacheRead, 0),
			CacheWrite:   max(u.CacheCreation.FiveMin, 0) + max(u.CacheCreation.OneHour, 0),
			CacheWrite1h: max(u.CacheCreation.OneHour, 0),
		}
		e.Requests = max(u.Requests, 0)
	}
	return e
}

// --- response shapes (allow-listed; everything else is ignored) ---

type row struct {
	StartingAt string `json:"starting_at"`
	Group      struct {
		Actor   json.RawMessage `json:"actor"`
		Product *string         `json:"product"`
		Model   *string         `json:"model"`
	} `json:"group"`
}

type usage struct {
	UncachedInput int64 `json:"uncached_input_tokens"`
	CacheCreation struct {
		OneHour int64 `json:"ephemeral_1h_input_tokens"`
		FiveMin int64 `json:"ephemeral_5m_input_tokens"`
	} `json:"cache_creation"`
	CacheRead int64 `json:"cache_read_input_tokens"`
	Output    int64 `json:"output_tokens"`
	Requests  int64 `json:"requests"`
}

func (u usage) plus(v usage) usage {
	u.UncachedInput += v.UncachedInput
	u.CacheCreation.OneHour += v.CacheCreation.OneHour
	u.CacheCreation.FiveMin += v.CacheCreation.FiveMin
	u.CacheRead += v.CacheRead
	u.Output += v.Output
	u.Requests += v.Requests
	return u
}

type usagePage struct {
	Data []struct {
		row
		Usage *usage `json:"usage"`
	} `json:"data"`
	HasMore  bool   `json:"has_more"`
	NextPage string `json:"next_page"`
}

type costPage struct {
	Data []struct {
		row
		Cost *struct {
			Amount   string `json:"amount"`
			Currency string `json:"currency"`
		} `json:"cost"`
	} `json:"data"`
	HasMore  bool   `json:"has_more"`
	NextPage string `json:"next_page"`
}

// actorOf maps the report's actor to ours, and a stable key for the event id.
// A user with an email becomes an email actor, so it links to the person with
// that email (D13); otherwise the vendor's identifier is kept.
func actorOf(raw json.RawMessage) (event.Actor, string) {
	var a struct {
		Type             string  `json:"type"`
		Email            *string `json:"email_address"`
		UserID           string  `json:"user_id"`
		ServiceAccountID string  `json:"service_account_id"`
		KeyRef           string  `json:"api_key_id"`
		Subject          *string `json:"subject"`
		Provider         struct {
			Type string `json:"type"`
		} `json:"provider"`
	}
	if len(raw) == 0 || string(raw) == "null" || json.Unmarshal(raw, &a) != nil {
		return event.Actor{}, ""
	}
	// the reference that goes into the event id uses its own prefix, so the
	// id never depends on how actor kinds are named
	external := func(id string, kind event.ActorKind, refPrefix string) (event.Actor, string) {
		if !usable(id) {
			return event.Actor{}, ""
		}
		return event.Actor{ExternalID: id, Kind: kind}, refPrefix + ":" + id
	}
	switch a.Type {
	case "user_actor":
		if a.Email != nil {
			if email := strings.ToLower(strings.TrimSpace(*a.Email)); usable(email) && strings.Contains(email, "@") {
				return event.Actor{Email: email}, "email:" + email
			}
		}
		return external(a.UserID, event.ActorVendorUser, "vendor_user")
	case "service_account_actor":
		return external(a.ServiceAccountID, event.ActorVendorUser, "vendor_user")
	case "api_actor":
		return external(a.KeyRef, event.ActorAPIKey, "api_key")
	case "federated_actor":
		if a.Subject != nil && a.Provider.Type != "" {
			return external(a.Provider.Type+":"+*a.Subject, event.ActorVendorUser, "vendor_user")
		}
	}
	return event.Actor{}, ""
}

// usable reports whether an identifier fits the event rules: short, no spaces.
func usable(s string) bool {
	return s != "" && len(s) <= 256 && !strings.ContainsAny(s, " \t\r\n")
}

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// centsToMoney converts an amount in fractional cents ("41280.000000" is
// $412.80) to micro-dollars, rounding to the nearest micro-dollar.
func centsToMoney(s string) (event.Money, error) {
	cents, err := event.ParseMoney(s) // the cents, scaled by 1e6
	if err != nil {
		return 0, err
	}
	if cents < 0 {
		return 0, errors.New("negative amount")
	}
	return (cents + 50) / 100, nil
}

// --- HTTP ---

func (i *Importer) now() time.Time {
	if i.Now != nil {
		return i.Now()
	}
	return time.Now()
}

// apiError is an error the API returned; it never includes the key.
type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string {
	switch e.status {
	case http.StatusUnauthorized:
		return "Anthropic rejected the key (401): check that it is an Admin API key or a key with the read:analytics scope"
	case http.StatusForbidden:
		return "the key may not read usage (403): " + e.message
	}
	return fmt.Sprintf("Anthropic API error %d: %s", e.status, e.message)
}

func (i *Importer) get(ctx context.Context, c importers.Credentials, path string, q url.Values, out any) error {
	base := i.BaseURL
	if base == "" {
		base = defaultBaseURL
	}
	client := i.Client
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	sleep := i.Sleep
	if sleep == nil {
		sleep = func(d time.Duration) {
			select {
			case <-time.After(d):
			case <-ctx.Done():
			}
		}
	}
	u := base + path + "?" + q.Encode()
	var last error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return err
		}
		req.Header.Set("x-api-key", c["api_key"])
		req.Header.Set("anthropic-version", apiVersion)
		req.Header.Set("anthropic-beta", betaHeader)
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Tokenkitty/"+i.Version+" (https://github.com/tokenkitty/tokenkitty)")
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = fmt.Errorf("anthropic: %w", err)
			if attempt < maxAttempts {
				sleep(backoff(attempt, ""))
			}
			continue
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		_ = resp.Body.Close()
		if err != nil {
			return fmt.Errorf("anthropic: read response: %w", err)
		}
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal(body, out); err != nil {
				return fmt.Errorf("anthropic: unexpected response: %w", err)
			}
			return nil
		}
		last = &apiError{status: resp.StatusCode, message: errorMessage(body)}
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
			return last
		}
		if attempt < maxAttempts {
			sleep(backoff(attempt, resp.Header.Get("retry-after")))
		}
	}
	return last
}

// backoff waits as long as retry-after says (at most a minute), else 2, 4, 8 s.
func backoff(attempt int, retryAfter string) time.Duration {
	if s, err := strconv.Atoi(retryAfter); err == nil && s > 0 {
		return min(time.Duration(s)*time.Second, time.Minute)
	}
	return time.Duration(1<<attempt) * time.Second
}

// errorMessage reads the API's {"error": {"type", "message"}} body, cut short.
func errorMessage(body []byte) string {
	var e struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := "no details"
	if json.Unmarshal(body, &e) == nil && (e.Error.Message != "" || e.Error.Type != "") {
		msg = strings.TrimSpace(e.Error.Type + ": " + e.Error.Message)
	}
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return msg
}
