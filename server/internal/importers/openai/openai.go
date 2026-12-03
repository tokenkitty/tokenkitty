// Package openai imports API costs from OpenAI's organization Costs API
// (M3.6, D53).
//
// Verified against the API reference on 2026-12-03; not yet against a live
// organization. It reads
//
//	GET /v1/organization/users   user ids and emails, to link people
//	GET /v1/organization/costs   daily cost grouped by user, API key and line item
//
// OpenAI recommends the Costs API for money; its line items also carry the
// token type and quantity, so tokens come from the same report. The API cannot
// tell Codex traffic from other API traffic, so an admin lists the API key
// ids Codex uses: their costs become tool codex and reconcile with local
// Codex logs (D6); every other cost is tool other.
package openai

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
	defaultBaseURL = "https://api.openai.com"
	maxSpan        = 180 * 24 * time.Hour // the most daily buckets one request returns
	maxBody        = 32 << 20
	maxAttempts    = 4
)

// Importer reads one organization's costs with an Admin API key.
type Importer struct {
	Version string
	BaseURL string
	Client  *http.Client
	Sleep   func(time.Duration)
}

var _ importers.Importer = (*Importer)(nil)

func (i *Importer) Name() string  { return "openai" }
func (i *Importer) Label() string { return "OpenAI API" }

func (i *Importer) Fields() []importers.Field {
	return []importers.Field{
		{Name: "admin_key", Label: "Admin API key", Secret: true, Required: true,
			Help: "An OpenAI Admin API key (sk-admin-…). Only an organization owner can create one."},
		{Name: "codex_keys", Label: "API key ids used by Codex",
			Help: "Optional, comma-separated (key_…). Their costs count as Codex, so they reconcile with Codex usage read on developers' machines instead of being added to it."},
	}
}

// Test lists one user, a cheap request that needs the admin key.
func (i *Importer) Test(ctx context.Context, c importers.Credentials) error {
	var out usersPage
	return i.get(ctx, c, "/v1/organization/users", url.Values{"limit": {"1"}}, &out)
}

// Fetch returns one event per UTC day, user, API key and model.
func (i *Importer) Fetch(ctx context.Context, c importers.Credentials, from, to time.Time) ([]event.ImportedEvent, error) {
	emails, err := i.users(ctx, c)
	if err != nil {
		return nil, err
	}
	codex := map[string]bool{}
	for _, k := range strings.Split(c["codex_keys"], ",") {
		if k = strings.TrimSpace(k); k != "" {
			codex[k] = true
		}
	}

	from, to = from.UTC().Truncate(24*time.Hour), to.UTC()
	groups := map[groupKey]*group{}
	var order []groupKey
	for start := from; start.Before(to); start = start.Add(maxSpan) {
		end := start.Add(maxSpan)
		if end.After(to) {
			end = to
		}
		days := int(end.Sub(start).Hours()/24) + 1
		for page := ""; ; {
			q := url.Values{
				"start_time":   {strconv.FormatInt(start.Unix(), 10)},
				"end_time":     {strconv.FormatInt(end.Unix(), 10)},
				"bucket_width": {"1d"},
				"group_by":     {"user_id", "api_key_id", "line_item"},
				"limit":        {strconv.Itoa(min(max(days, 1), 180))},
			}
			if page != "" {
				q.Set("page", page)
			}
			var p costsPage
			if err := i.get(ctx, c, "/v1/organization/costs", q, &p); err != nil {
				return nil, err
			}
			for _, b := range p.Data {
				day := time.Unix(b.StartTime, 0).UTC()
				for _, r := range b.Results {
					if !strings.EqualFold(r.Amount.Currency, "usd") {
						continue
					}
					k := groupKey{day, str(r.UserID), str(r.KeyRef), strings.ToLower(str(r.Model))}
					g := groups[k]
					if g == nil {
						g = &group{cost: new(big.Rat)}
						groups[k] = g
						order = append(order, k)
					}
					if err := g.add(r); err != nil {
						return nil, err
					}
				}
			}
			if !p.HasMore || p.NextPage == nil || *p.NextPage == "" {
				break
			}
			page = *p.NextPage
		}
	}

	out := make([]event.ImportedEvent, 0, len(order))
	for _, k := range order {
		out = append(out, toEvent(k, groups[k], emails, codex))
	}
	return out, nil
}

type groupKey struct {
	day                 time.Time
	user, keyRef, model string
}

type group struct {
	cost                           *big.Rat
	in, out, cacheRead, cacheWrite int64
}

func (g *group) add(r costResult) error {
	v, ok := new(big.Rat).SetString(string(r.Amount.Value))
	if !ok {
		return fmt.Errorf("openai: amount %q is not a number", r.Amount.Value)
	}
	g.cost.Add(g.cost, v)
	n := int64(0)
	if r.Quantity != "" {
		q, ok := new(big.Rat).SetString(string(r.Quantity))
		if ok && q.Sign() > 0 {
			if str(r.QuantityUnit) == "1000_tokens" {
				q.Mul(q, big.NewRat(1000, 1))
			}
			if str(r.QuantityUnit) == "tokens" || str(r.QuantityUnit) == "1000_tokens" {
				f, _ := q.Float64()
				n = int64(f + 0.5)
			}
		}
	}
	switch str(r.TokenType) {
	case "input":
		g.in += n
	case "output":
		g.out += n
	case "input_cached":
		g.cacheRead += n
	case "input_cache_write_30m", "input_cache_write_12h":
		g.cacheWrite += n
	}
	return nil
}

func toEvent(k groupKey, g *group, emails map[string]string, codex map[string]bool) event.ImportedEvent {
	tool := event.ToolOther
	if k.keyRef != "" && codex[k.keyRef] {
		tool = event.ToolCodex
	}
	var actor event.Actor
	ref := "unknown"
	switch {
	case emails[k.user] != "":
		actor, ref = event.Actor{Email: emails[k.user]}, "email:"+emails[k.user]
	case usable(k.user):
		actor, ref = event.Actor{ExternalID: k.user, Kind: event.ActorVendorUser}, "user:"+k.user
	case usable(k.keyRef):
		actor, ref = event.Actor{ExternalID: k.keyRef, Kind: event.ActorAPIKey}, "keyref:"+k.keyRef
	}
	cost := toMoney(g.cost)
	return event.ImportedEvent{
		UsageEvent: event.UsageEvent{
			// the key is part of the identity: one user's usage on two keys is two rows
			EventID:         event.AggregateID(event.SourceOpenAIAPI, ref+"\x1f"+k.keyRef, k.day, k.model),
			Source:          event.SourceOpenAIAPI,
			Tool:            tool,
			Origin:          event.OriginAPI,
			Granularity:     event.GranularityDaily,
			OccurredAt:      k.day,
			Model:           k.model,
			Provider:        event.ProviderOpenAI,
			Tokens:          event.Tokens{Input: g.in, Output: g.out, CacheRead: g.cacheRead, CacheWrite: g.cacheWrite},
			CostReportedUSD: &cost,
			BillingMode:     event.BillingAPI,
		},
		Actor: actor,
	}
}

// users maps user ids to lowercase emails.
func (i *Importer) users(ctx context.Context, c importers.Credentials) (map[string]string, error) {
	out := map[string]string{}
	for after := ""; ; {
		q := url.Values{"limit": {"100"}}
		if after != "" {
			q.Set("after", after)
		}
		var p usersPage
		if err := i.get(ctx, c, "/v1/organization/users", q, &p); err != nil {
			return nil, err
		}
		for _, u := range p.Data {
			if u.Email != nil {
				if e := strings.ToLower(strings.TrimSpace(*u.Email)); strings.Contains(e, "@") && usable(e) {
					out[u.ID] = e
				}
			}
		}
		if !p.HasMore || p.LastID == nil || *p.LastID == "" {
			return out, nil
		}
		after = *p.LastID
	}
}

func usable(s string) bool { return s != "" && len(s) <= 256 && !strings.ContainsAny(s, " \t\r\n") }

func str(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

// toMoney rounds dollars to micro-dollars, half up; a credit (negative) counts as 0.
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

// --- response shapes (allow-listed) ---

type usersPage struct {
	Data []struct {
		ID    string  `json:"id"`
		Email *string `json:"email"`
	} `json:"data"`
	HasMore bool    `json:"has_more"`
	LastID  *string `json:"last_id"`
}

type costResult struct {
	Amount struct {
		Value    json.Number `json:"value"`
		Currency string      `json:"currency"`
	} `json:"amount"`
	UserID       *string     `json:"user_id"`
	KeyRef       *string     `json:"api_key_id"`
	Model        *string     `json:"model"`
	TokenType    *string     `json:"token_type"`
	Quantity     json.Number `json:"quantity"`
	QuantityUnit *string     `json:"quantity_unit"`
}

type costsPage struct {
	Data []struct {
		StartTime int64        `json:"start_time"`
		Results   []costResult `json:"results"`
	} `json:"data"`
	HasMore  bool    `json:"has_more"`
	NextPage *string `json:"next_page"`
}

// --- HTTP ---

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string {
	if e.status == http.StatusUnauthorized || e.status == http.StatusForbidden {
		return fmt.Sprintf("OpenAI rejected the key (%d): check that it is an Admin API key", e.status)
	}
	return fmt.Sprintf("OpenAI API error %d: %s", e.status, e.message)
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
		req.Header.Set("Authorization", "Bearer "+c["admin_key"])
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "Tokenkitty/"+i.Version+" (https://github.com/tokenkitty/tokenkitty)")
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = fmt.Errorf("openai: %w", err)
			if attempt < maxAttempts {
				sleep(backoff(attempt, ""))
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		_ = resp.Body.Close()
		if err != nil {
			return fmt.Errorf("openai: read response: %w", err)
		}
		if resp.StatusCode == http.StatusOK {
			dec := json.NewDecoder(strings.NewReader(string(data)))
			dec.UseNumber()
			if err := dec.Decode(out); err != nil {
				return fmt.Errorf("openai: unexpected response: %w", err)
			}
			return nil
		}
		last = &apiError{status: resp.StatusCode, message: errorMessage(data)}
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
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
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	msg := "no details"
	if json.Unmarshal(body, &e) == nil && e.Error.Message != "" {
		msg = e.Error.Message
	}
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return msg
}
