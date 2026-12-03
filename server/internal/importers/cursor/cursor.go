// Package cursor imports usage from the Cursor team Admin API (M3.3, D51).
//
// API verified against the docs on 2026-12-03 (cursor.com/docs now redirects
// to docs.grok.com/build/agents-window/account/teams/admin-api); not yet
// against a live team. It reads POST /teams/filtered-usage-events: one row per
// request, with the user's email, model, tokens and chargedCents, the amount
// that reconciles with the team's spend.
package cursor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/server/internal/importers"
)

const (
	defaultBaseURL = "https://api.cursor.com"
	pageSize       = 1000
	maxSpan        = 7 * 24 * time.Hour // shorter windows, as the docs advise when the endpoint is slow
	maxBody        = 32 << 20
	maxAttempts    = 4
)

// Importer reads one Cursor team's usage with an Admin API key.
type Importer struct {
	Version string
	BaseURL string // default https://api.cursor.com; tests point it at a fake
	Client  *http.Client
	Sleep   func(time.Duration)
}

var _ importers.Importer = (*Importer)(nil)

func (i *Importer) Name() string  { return "cursor" }
func (i *Importer) Label() string { return "Cursor (Teams and Enterprise)" }

func (i *Importer) Fields() []importers.Field {
	return []importers.Field{{
		Name: "api_key", Label: "Admin API key", Secret: true, Required: true,
		Help: "A Cursor team Admin API key. A team admin creates it in the team dashboard settings.",
	}}
}

// Test lists the team's members, a cheap request that needs the admin key.
func (i *Importer) Test(ctx context.Context, c importers.Credentials) error {
	var out struct {
		TeamMembers []json.RawMessage `json:"teamMembers"`
	}
	return i.do(ctx, c, http.MethodGet, "/teams/members", nil, &out)
}

// Fetch returns one event per request from from to to.
func (i *Importer) Fetch(ctx context.Context, c importers.Credentials, from, to time.Time) ([]event.ImportedEvent, error) {
	var out []event.ImportedEvent
	seen := map[string]int{}
	for start := from.UTC(); start.Before(to); start = start.Add(maxSpan) {
		end := start.Add(maxSpan)
		if end.After(to) {
			end = to
		}
		for page := 1; ; page++ {
			// both bounds are inclusive: stop one millisecond before end
			body := map[string]any{"startDate": start.UnixMilli(), "endDate": end.UnixMilli() - 1, "page": page, "pageSize": pageSize}
			var resp eventsPage
			if err := i.do(ctx, c, http.MethodPost, "/teams/filtered-usage-events", body, &resp); err != nil {
				return nil, err
			}
			for _, r := range resp.UsageEvents {
				e, ok, err := toEvent(r, seen)
				if err != nil {
					return nil, err
				}
				if ok {
					out = append(out, e)
				}
			}
			if !resp.Pagination.HasNextPage || len(resp.UsageEvents) == 0 {
				break
			}
		}
	}
	return out, nil
}

// --- response shape (allow-listed) ---

type usageRow struct {
	Timestamp        string      `json:"timestamp"`
	UserEmail        string      `json:"userEmail"`
	ServiceAccountID string      `json:"serviceAccountId"`
	ConversationID   string      `json:"conversationId"`
	Repo             string      `json:"repo"`
	Model            string      `json:"model"`
	Kind             string      `json:"kind"`
	ChargedCents     json.Number `json:"chargedCents"`
	TokenUsage       *struct {
		Input      int64 `json:"inputTokens"`
		Output     int64 `json:"outputTokens"`
		CacheWrite int64 `json:"cacheWriteTokens"`
		CacheRead  int64 `json:"cacheReadTokens"`
	} `json:"tokenUsage"`
}

type eventsPage struct {
	UsageEvents []usageRow `json:"usageEvents"`
	Pagination  struct {
		HasNextPage bool `json:"hasNextPage"`
	} `json:"pagination"`
}

func toEvent(r usageRow, seen map[string]int) (event.ImportedEvent, bool, error) {
	ms, err := strconv.ParseInt(r.Timestamp, 10, 64)
	if err != nil || ms <= 0 {
		return event.ImportedEvent{}, false, nil // a row without a time cannot be placed
	}
	at := time.UnixMilli(ms).UTC()
	email := strings.ToLower(strings.TrimSpace(r.UserEmail))
	model := strings.ToLower(strings.TrimSpace(r.Model))

	// rows have no id: time, person, session and model identify one; a counter
	// keeps two rows with the same values apart. Cost and tokens are left out,
	// so a corrected row replaces the old one instead of adding to it.
	base := strings.Join([]string{r.Timestamp, email, r.ServiceAccountID, r.ConversationID, model, r.Kind}, "\x1f")
	n := seen[base]
	seen[base] = n + 1
	ref := base + "\x1f" + strconv.Itoa(n)

	billing := event.BillingAPI
	if strings.HasPrefix(strings.ToLower(r.Kind), "included") {
		billing = event.BillingSeat // covered by the seat: shown as API-equivalent value
	}
	e := event.ImportedEvent{
		UsageEvent: event.UsageEvent{
			EventID:     event.TurnID(event.SourceCursorAPI, ref),
			Source:      event.SourceCursorAPI,
			Tool:        event.ToolCursor,
			Origin:      event.OriginAPI,
			Granularity: event.GranularityTurn,
			OccurredAt:  at,
			SessionID:   r.ConversationID,
			Model:       model,
			Provider:    provider(model),
			Requests:    1,
			BillingMode: billing,
		},
	}
	if event.CheckRepo(r.Repo) == nil {
		e.Repo = r.Repo // Bugbot reviews name their repo
	}
	if e.SessionID != "" && (len(e.SessionID) > 256 || strings.ContainsAny(e.SessionID, " \t\r\n")) {
		e.SessionID = ""
	}
	if t := r.TokenUsage; t != nil {
		e.Tokens = event.Tokens{Input: max(t.Input, 0), Output: max(t.Output, 0), CacheWrite: max(t.CacheWrite, 0), CacheRead: max(t.CacheRead, 0)}
	}
	if r.ChargedCents != "" {
		m, err := centsToMoney(string(r.ChargedCents))
		if err != nil {
			return event.ImportedEvent{}, false, fmt.Errorf("cursor: chargedCents %q: %w", r.ChargedCents, err)
		}
		e.CostReportedUSD = &m
	}
	switch {
	case email != "" && strings.Contains(email, "@") && len(email) <= 256 && !strings.ContainsAny(email, " \t"):
		e.Actor = event.Actor{Email: email}
	case r.ServiceAccountID != "" && len(r.ServiceAccountID) <= 256 && !strings.ContainsAny(r.ServiceAccountID, " \t"):
		e.Actor = event.Actor{ExternalID: r.ServiceAccountID, Kind: event.ActorVendorUser}
	}
	return e, true, nil
}

// provider names the model's maker; Cursor's own models are Cursor's.
func provider(model string) event.Provider {
	switch {
	case strings.HasPrefix(model, "claude"):
		return event.ProviderAnthropic
	case strings.HasPrefix(model, "gpt"), strings.HasPrefix(model, "o1"), strings.HasPrefix(model, "o3"), strings.HasPrefix(model, "o4"):
		return event.ProviderOpenAI
	case strings.HasPrefix(model, "gemini"):
		return event.ProviderGoogle
	case strings.HasPrefix(model, "composer"), strings.HasPrefix(model, "cursor"), model == "auto", model == "default":
		return event.ProviderCursor
	}
	return event.ProviderOther
}

// centsToMoney converts a decimal amount of cents ("21.36232") to
// micro-dollars exactly, rounding half up at the sixth decimal of a dollar.
func centsToMoney(s string) (event.Money, error) {
	r, ok := new(big.Rat).SetString(s)
	if !ok {
		return 0, errors.New("not a number")
	}
	if r.Sign() < 0 {
		return 0, errors.New("negative amount")
	}
	micro := new(big.Rat).Mul(r, big.NewRat(10_000, 1)) // 1 cent = 10,000 micro-dollars
	n := new(big.Int).Quo(new(big.Int).Add(new(big.Int).Mul(micro.Num(), big.NewInt(2)), micro.Denom()), new(big.Int).Mul(micro.Denom(), big.NewInt(2)))
	if !n.IsInt64() {
		return 0, errors.New("too large")
	}
	return event.Money(n.Int64()), nil
}

// --- HTTP ---

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string {
	if e.status == http.StatusUnauthorized || e.status == http.StatusForbidden {
		return fmt.Sprintf("Cursor rejected the key (%d): check that it is a team Admin API key", e.status)
	}
	return fmt.Sprintf("Cursor API error %d: %s", e.status, e.message)
}

func (i *Importer) do(ctx context.Context, c importers.Credentials, method, path string, body any, out any) error {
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
	var payload []byte
	if body != nil {
		var err error
		if payload, err = json.Marshal(body); err != nil {
			return err
		}
	}
	var last error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.SetBasicAuth(c["api_key"], "")
		req.Header.Set("Accept", "application/json")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		req.Header.Set("User-Agent", "Tokenkitty/"+i.Version+" (https://github.com/tokenkitty/tokenkitty)")
		resp, err := client.Do(req)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = fmt.Errorf("cursor: %w", err)
			if attempt < maxAttempts {
				sleep(backoff(attempt, ""))
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		_ = resp.Body.Close()
		if err != nil {
			return fmt.Errorf("cursor: read response: %w", err)
		}
		if resp.StatusCode == http.StatusOK {
			dec := json.NewDecoder(bytes.NewReader(data))
			dec.UseNumber()
			if err := dec.Decode(out); err != nil {
				return fmt.Errorf("cursor: unexpected response: %w", err)
			}
			return nil
		}
		last = &apiError{status: resp.StatusCode, message: errorMessage(data)}
		if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
			return last
		}
		if attempt < maxAttempts {
			sleep(backoff(attempt, resp.Header.Get("Retry-After")))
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
		Error   any    `json:"error"`
		Message string `json:"message"`
	}
	msg := "no details"
	if json.Unmarshal(body, &e) == nil {
		switch v := e.Error.(type) {
		case string:
			msg = v
		case map[string]any:
			if m, ok := v["message"].(string); ok {
				msg = m
			}
		}
		if e.Message != "" {
			msg = e.Message
		}
	}
	if len(msg) > 300 {
		msg = msg[:300] + "…"
	}
	return msg
}
