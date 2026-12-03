// Package copilot imports GitHub Copilot usage from GitHub's billing API
// (M3.4, D52).
//
// Since June 1, 2026 Copilot is billed by usage in AI credits (1 credit =
// $0.01). The importer reads the organization's AI credit usage report,
// verified against the docs on 2026-12-03 (REST API version 2026-03-10); not
// yet against a live organization:
//
//	GET /orgs/{org}/copilot/billing/seats                             who holds a seat
//	GET /organizations/{org}/settings/billing/ai_credit/usage?year&month&day[&user]
//
// The report gives per-user numbers only when asked one user at a time, so
// for each UTC day with usage it asks once per seat holder. Usage the users'
// reports do not cover (someone who has left, for example) goes to the
// source's catch-all actor, so the organization's total is kept.
package copilot

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/server/internal/importers"
)

const (
	defaultBaseURL = "https://api.github.com"
	apiVersion     = "2026-03-10"
	maxBody        = 32 << 20
	maxAttempts    = 4
	maxDays        = 31 // the first run imports at most this many days
)

// Importer reads one GitHub organization's Copilot usage.
type Importer struct {
	Version string
	BaseURL string
	Client  *http.Client
	Sleep   func(time.Duration)
}

var _ importers.Importer = (*Importer)(nil)

func (i *Importer) Name() string  { return "copilot" }
func (i *Importer) Label() string { return "GitHub Copilot (Business and Enterprise)" }

func (i *Importer) Fields() []importers.Field {
	return []importers.Field{
		{Name: "org", Label: "GitHub organization", Required: true, Help: "The organization's login, for example acme."},
		{Name: "token", Label: "Access token", Secret: true, Required: true,
			Help: "A token of an organization owner or billing manager that can read Copilot seats (read:org or manage_billing:copilot) and the organization's billing usage."},
	}
}

// Test lists one seat, which needs an owner's token.
func (i *Importer) Test(ctx context.Context, c importers.Credentials) error {
	var out seatsPage
	return i.get(ctx, c, "/orgs/"+url.PathEscape(c["org"])+"/copilot/billing/seats", url.Values{"per_page": {"1"}}, &out)
}

type seat struct{ login, email string }

func (i *Importer) seats(ctx context.Context, c importers.Credentials) ([]seat, error) {
	var out []seat
	for page := 1; ; page++ {
		var p seatsPage
		if err := i.get(ctx, c, "/orgs/"+url.PathEscape(c["org"])+"/copilot/billing/seats",
			url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}}, &p); err != nil {
			return nil, err
		}
		for _, s := range p.Seats {
			if s.Assignee == nil || s.Assignee.Login == "" || s.Assignee.Type == "Organization" {
				continue
			}
			email := ""
			if s.Assignee.Email != nil {
				email = strings.ToLower(strings.TrimSpace(*s.Assignee.Email))
			}
			out = append(out, seat{login: s.Assignee.Login, email: email})
		}
		if len(p.Seats) < 100 {
			return out, nil
		}
	}
}

// Fetch returns one event per UTC day, user, product, SKU and model.
func (i *Importer) Fetch(ctx context.Context, c importers.Credentials, from, to time.Time) ([]event.ImportedEvent, error) {
	first := from.UTC().Truncate(24 * time.Hour)
	last := to.UTC().Add(-time.Nanosecond).Truncate(24 * time.Hour)
	if days := int(last.Sub(first)/(24*time.Hour)) + 1; days > maxDays {
		first = last.Add(-(maxDays - 1) * 24 * time.Hour)
	}
	var seats []seat
	var out []event.ImportedEvent
	for day := first; !day.After(last); day = day.Add(24 * time.Hour) {
		org, err := i.report(ctx, c, day, "")
		if err != nil {
			return nil, err
		}
		if len(org) == 0 {
			continue
		}
		if seats == nil {
			if seats, err = i.seats(ctx, c); err != nil {
				return nil, err
			}
		}
		// what the per-user reports leave over is kept under the catch-all actor
		rest := map[itemKey]item{}
		for k, it := range org {
			rest[k] = it
		}
		for _, s := range seats {
			mine, err := i.report(ctx, c, day, s.login)
			if err != nil {
				return nil, err
			}
			for k, it := range mine {
				out = append(out, toEvent(day, k, it, s))
				rest[k] = rest[k].minus(it)
			}
		}
		for k, it := range rest {
			if it.positive() {
				out = append(out, toEvent(day, k, it, seat{}))
			}
		}
	}
	return out, nil
}

type itemKey struct{ product, sku, model string }

// item is one usage line: tokens and the net amount in micro-dollars.
type item struct {
	in, out, cacheRead, cacheWrite int64
	net                            *big.Rat // dollars
}

func (a item) minus(b item) item {
	r := item{in: a.in - b.in, out: a.out - b.out, cacheRead: a.cacheRead - b.cacheRead, cacheWrite: a.cacheWrite - b.cacheWrite, net: new(big.Rat)}
	if a.net != nil {
		r.net.Set(a.net)
	}
	if b.net != nil {
		r.net.Sub(r.net, b.net)
	}
	return r
}

func (a item) positive() bool {
	return a.in > 0 || a.out > 0 || a.cacheRead > 0 || a.cacheWrite > 0 || (a.net != nil && a.net.Sign() > 0)
}

// report reads one day's AI credit usage, for one user or ("") the whole organization.
func (i *Importer) report(ctx context.Context, c importers.Credentials, day time.Time, user string) (map[itemKey]item, error) {
	q := url.Values{"year": {strconv.Itoa(day.Year())}, "month": {strconv.Itoa(int(day.Month()))}, "day": {strconv.Itoa(day.Day())}}
	if user != "" {
		q.Set("user", user)
	}
	var r usageReport
	if err := i.get(ctx, c, "/organizations/"+url.PathEscape(c["org"])+"/settings/billing/ai_credit/usage", q, &r); err != nil {
		return nil, err
	}
	out := map[itemKey]item{}
	for _, u := range r.UsageItems {
		k := itemKey{strings.TrimSpace(u.Product), strings.TrimSpace(u.SKU), strings.ToLower(strings.TrimSpace(u.Model))}
		net, ok := new(big.Rat).SetString(string(u.NetAmount))
		if !ok {
			return nil, fmt.Errorf("copilot: netAmount %q is not a number", u.NetAmount)
		}
		it := out[k]
		it.in += max(u.TokenInput, 0)
		it.out += max(u.TokenOutput, 0)
		it.cacheRead += max(u.TokenCacheRead, 0)
		it.cacheWrite += max(u.TokenCacheWrite, 0)
		if it.net == nil {
			it.net = new(big.Rat)
		}
		it.net.Add(it.net, net)
		out[k] = it
	}
	return out, nil
}

func toEvent(day time.Time, k itemKey, it item, s seat) event.ImportedEvent {
	ref := "unknown"
	var actor event.Actor
	switch {
	case s.email != "" && strings.Contains(s.email, "@") && !strings.ContainsAny(s.email, " \t") && len(s.email) <= 256:
		actor, ref = event.Actor{Email: s.email}, "email:"+s.email
	case s.login != "":
		actor, ref = event.Actor{ExternalID: s.login, Kind: event.ActorVendorUser}, "login:"+s.login
	}
	e := event.ImportedEvent{
		UsageEvent: event.UsageEvent{
			EventID:     event.AggregateID(event.SourceCopilotAPI, ref, day, k.model+"\x1f"+k.sku+"\x1f"+k.product),
			Source:      event.SourceCopilotAPI,
			Tool:        event.ToolCopilot,
			Origin:      event.OriginAPI,
			Granularity: event.GranularityDaily,
			OccurredAt:  day,
			Model:       k.model,
			Provider:    provider(k.model),
			Tokens: event.Tokens{
				Input: max(it.in, 0), Output: max(it.out, 0), CacheRead: max(it.cacheRead, 0), CacheWrite: max(it.cacheWrite, 0),
			},
			Requests:    0,
			BillingMode: event.BillingAPI,
		},
		Actor: actor,
	}
	if it.net != nil {
		m := toMoney(it.net)
		e.CostReportedUSD = &m
	}
	return e
}

// toMoney rounds a dollar amount to micro-dollars, half up; negative becomes 0.
func toMoney(d *big.Rat) event.Money {
	if d.Sign() <= 0 {
		return 0
	}
	micro := new(big.Rat).Mul(d, big.NewRat(1_000_000, 1))
	n := new(big.Int).Quo(new(big.Int).Add(new(big.Int).Mul(micro.Num(), big.NewInt(2)), micro.Denom()), new(big.Int).Mul(micro.Denom(), big.NewInt(2)))
	if !n.IsInt64() {
		return 0
	}
	return event.Money(n.Int64())
}

func provider(model string) event.Provider {
	switch {
	case strings.HasPrefix(model, "claude"):
		return event.ProviderAnthropic
	case strings.HasPrefix(model, "gpt"), strings.HasPrefix(model, "o1"), strings.HasPrefix(model, "o3"), strings.HasPrefix(model, "o4"):
		return event.ProviderOpenAI
	case strings.HasPrefix(model, "gemini"):
		return event.ProviderGoogle
	}
	return event.ProviderGitHub
}

// --- response shapes (allow-listed) ---

type seatsPage struct {
	Seats []struct {
		Assignee *struct {
			Login string  `json:"login"`
			Email *string `json:"email"`
			Type  string  `json:"type"`
		} `json:"assignee"`
	} `json:"seats"`
}

type usageReport struct {
	UsageItems []struct {
		Product         string      `json:"product"`
		SKU             string      `json:"sku"`
		Model           string      `json:"model"`
		NetAmount       json.Number `json:"netAmount"`
		TokenInput      int64       `json:"tokenInput"`
		TokenOutput     int64       `json:"tokenOutput"`
		TokenCacheRead  int64       `json:"tokenCacheRead"`
		TokenCacheWrite int64       `json:"tokenCacheWrite"`
	} `json:"usageItems"`
}

// --- HTTP ---

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string {
	switch e.status {
	case http.StatusUnauthorized:
		return "GitHub rejected the token (401)"
	case http.StatusForbidden, http.StatusNotFound:
		return fmt.Sprintf("the token cannot read this organization's Copilot billing (%d): %s", e.status, e.message)
	}
	return fmt.Sprintf("GitHub API error %d: %s", e.status, e.message)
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
		req.Header.Set("Authorization", "Bearer "+c["token"])
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", apiVersion)
		req.Header.Set("User-Agent", "Tokenkitty/"+i.Version+" (https://github.com/tokenkitty/tokenkitty)")
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = fmt.Errorf("copilot: %w", err)
			if attempt < maxAttempts {
				sleep(backoff(attempt, ""))
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		_ = resp.Body.Close()
		if err != nil {
			return fmt.Errorf("copilot: read response: %w", err)
		}
		if resp.StatusCode == http.StatusOK {
			dec := json.NewDecoder(strings.NewReader(string(data)))
			dec.UseNumber()
			if err := dec.Decode(out); err != nil {
				return fmt.Errorf("copilot: unexpected response: %w", err)
			}
			return nil
		}
		last = &apiError{status: resp.StatusCode, message: errorMessage(data)}
		// GitHub signals rate limits with 429, or 403 with remaining 0
		limited := resp.StatusCode == http.StatusTooManyRequests ||
			(resp.StatusCode == http.StatusForbidden && (resp.Header.Get("x-ratelimit-remaining") == "0" || resp.Header.Get("retry-after") != ""))
		if !limited && resp.StatusCode < 500 {
			return last
		}
		if attempt < maxAttempts {
			sleep(backoff(attempt, resp.Header.Get("retry-after")))
		}
	}
	return last
}

func backoff(attempt int, retryAfter string) time.Duration {
	if s, err := strconv.Atoi(retryAfter); err == nil && s > 0 {
		return min(time.Duration(s)*time.Second, time.Minute)
	}
	return time.Duration(1<<attempt) * time.Second
}

func errorMessage(body []byte) string {
	var e struct {
		Message string `json:"message"`
	}
	msg := "no details"
	if json.Unmarshal(body, &e) == nil && e.Message != "" {
		msg = e.Message
	}
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return msg
}
