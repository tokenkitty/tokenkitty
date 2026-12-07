// Package alerts evaluates budgets and the runaway-session rule every 15
// minutes and sends each alert once (M4.1, D57).
//
// An alert is claimed in alert_events under a unique key (budget, period,
// threshold; or the session) before it is sent, so it goes out once even when
// the job runs again or on two servers. A failed delivery is retried on the
// next runs, only to the channels that failed, up to MaxAttempts times.
package alerts

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math/big"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/notify"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

const (
	// DefaultEvery is how often the job runs.
	DefaultEvery = 15 * time.Minute
	// MaxAttempts is how many times an alert is tried before it stays failed.
	MaxAttempts = 5
	// RetryWindow is how long a failed alert keeps being retried.
	RetryWindow = 24 * time.Hour
	// RunawayWindow is how recently a session must have been active to alert.
	RunawayWindow = 24 * time.Hour
)

// Store is what the job needs from storage.
type Store interface {
	OrgInfo(ctx context.Context) (store.OrgInfo, error)
	ListBudgets(ctx context.Context) ([]store.Budget, error)
	BudgetStatusAt(ctx context.Context, b store.Budget, now time.Time) (store.BudgetStatus, error)
	GetRunawayRule(ctx context.Context) (store.RunawayRule, error)
	RunawaySessions(ctx context.Context, r store.RunawayRule, since time.Time) ([]store.RunawaySession, error)
	ClaimAlert(ctx context.Context, c store.AlertClaim, now time.Time) (store.Alert, bool, error)
	RecordDelivery(ctx context.Context, alertID string, failed []string, lastError string, now time.Time) error
	DueAlerts(ctx context.Context, since time.Time, maxAttempts int) ([]store.Alert, error)
}

// Sender delivers a message to one channel (notify.Service).
type Sender interface {
	Send(ctx context.Context, channelID string, m notify.Message) error
}

// Job evaluates and sends alerts.
type Job struct {
	Store  Store
	Sender Sender
	Logger *slog.Logger
	Now    func() time.Time // time.Now when nil
	// BaseURL is the dashboard's address (TOKENKITTY_BASE_URL); alerts link to
	// it when set.
	BaseURL string
}

func (j *Job) now() time.Time {
	if j.Now != nil {
		return j.Now()
	}
	return time.Now()
}

// Schedule runs the job now and then every `every` until ctx ends.
func (j *Job) Schedule(ctx context.Context, every time.Duration) {
	if every <= 0 {
		every = DefaultEvery
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		if err := j.Run(ctx); err != nil && ctx.Err() == nil {
			j.Logger.Error("alert run failed", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Run retries due deliveries, then claims and sends new alerts. It goes on
// after a failing budget, and returns the errors joined.
func (j *Job) Run(ctx context.Context) error {
	now := j.now()
	var errs []error
	if err := j.retry(ctx, now); err != nil {
		errs = append(errs, err)
	}
	if err := j.budgets(ctx, now); err != nil {
		errs = append(errs, err)
	}
	if err := j.runaway(ctx, now); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func (j *Job) retry(ctx context.Context, now time.Time) error {
	due, err := j.Store.DueAlerts(ctx, now.Add(-RetryWindow), MaxAttempts)
	if err != nil {
		return err
	}
	var errs []error
	for _, a := range due {
		if err := j.deliver(ctx, a, now); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// deliver sends an alert to its pending channels and records the result. A
// channel deleted since the alert was claimed is skipped.
func (j *Job) deliver(ctx context.Context, a store.Alert, now time.Time) error {
	if len(a.Channels) == 0 {
		return j.Store.RecordDelivery(ctx, a.ID, nil, "", now)
	}
	msg := notify.Message{Event: a.Kind, Title: a.Title, Text: a.Text, Data: a.Data}
	if j.BaseURL != "" {
		page := "/budgets"
		if a.Kind == store.AlertRunaway {
			page = "/sessions"
		}
		msg.Link = j.BaseURL + page
	}
	var failed, problems []string
	for _, ch := range a.Channels {
		err := j.Sender.Send(ctx, ch, msg)
		switch {
		case err == nil, errors.Is(err, store.ErrNotFound):
		default:
			failed = append(failed, ch)
			problems = append(problems, err.Error())
			j.Logger.Warn("alert delivery failed", "alert_id", a.ID, "channel_id", ch, "err", err)
		}
	}
	return j.Store.RecordDelivery(ctx, a.ID, failed, strings.Join(problems, "; "), now)
}

func (j *Job) budgets(ctx context.Context, now time.Time) error {
	list, err := j.Store.ListBudgets(ctx)
	if err != nil || len(list) == 0 {
		return err
	}
	info, err := j.Store.OrgInfo(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, b := range list {
		if err := j.budget(ctx, b, info.Name, now); err != nil {
			errs = append(errs, fmt.Errorf("budget %s: %w", b.ID, err))
		}
	}
	return errors.Join(errs...)
}

// budget claims every threshold crossed in the current period. Only the highest
// one is sent. A lower threshold is new only when spend jumped past it in the
// same run as a higher one, or a higher one already went out; either way it is
// kept as superseded, so it never goes out later.
func (j *Job) budget(ctx context.Context, b store.Budget, orgName string, now time.Time) error {
	st, err := j.Store.BudgetStatusAt(ctx, b, now)
	if err != nil {
		return err
	}
	crossed := store.Crossed(b.Thresholds, st.Percent)
	if len(crossed) == 0 {
		return nil
	}
	var send *store.Alert
	for i, t := range crossed {
		c := budgetClaim(b, st, t, orgName)
		if i < len(crossed)-1 {
			c.Status = store.AlertSuperseded
		}
		a, ok, err := j.Store.ClaimAlert(ctx, c, now)
		if err != nil {
			return err
		}
		if ok && a.Status == store.AlertPending {
			send = &a
		}
	}
	if send == nil {
		return nil
	}
	return j.deliver(ctx, *send, now)
}

var periodWords = map[string]string{store.PeriodDay: "daily", store.PeriodWeek: "weekly", store.PeriodMonth: "monthly"}

func budgetClaim(b store.Budget, st store.BudgetStatus, threshold int, orgName string) store.AlertClaim {
	who := b.ScopeLabel
	if b.Scope == store.ScopeOrg || who == "" {
		who = orgName
	}
	their := "its"
	if b.Scope == store.ScopePerson {
		their = "their"
	}
	title := fmt.Sprintf("%s reached %d%% of %s %s budget", who, threshold, their, periodWords[b.Period])
	when := "in " + st.Period.Key
	if b.Period == store.PeriodDay {
		when = "on " + st.Period.Key
	}
	text := fmt.Sprintf("%s of %s spent %s (%s%%).",
		usd(st.SpentUSD), usd(b.AmountUSD), when, trimPercent(st.Percent))
	return store.AlertClaim{
		Kind: store.AlertBudget, RefID: b.ID, PeriodKey: st.Period.Key, Threshold: threshold,
		Title: title, Text: text, Channels: b.Channels,
		Data: map[string]any{
			"budget_id": b.ID, "scope": b.Scope, "scope_id": b.ScopeID, "scope_label": who, "period": b.Period,
			"period_key": st.Period.Key, "from": st.Period.From, "to": st.Period.To, "threshold": threshold,
			"percent": st.Percent, "spent_usd": st.SpentUSD, "amount_usd": b.AmountUSD,
		},
	}
}

func (j *Job) runaway(ctx context.Context, now time.Time) error {
	rule, err := j.Store.GetRunawayRule(ctx)
	if err != nil || !rule.Enabled() {
		return err
	}
	list, err := j.Store.RunawaySessions(ctx, rule, now.Add(-RunawayWindow))
	if err != nil {
		return err
	}
	var errs []error
	for _, s := range list {
		a, ok, err := j.Store.ClaimAlert(ctx, runawayClaim(s, rule), now)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if ok && a.Status == store.AlertPending {
			if err := j.deliver(ctx, a, now); err != nil {
				errs = append(errs, err)
			}
		}
	}
	return errors.Join(errs...)
}

// runawayClaim describes a session by its metadata only: tool, person, repo,
// times, tokens and cost. Never prompts, paths or commands.
func runawayClaim(s store.RunawaySession, r store.RunawayRule) store.AlertClaim {
	var why []string
	if s.OverCost {
		why = append(why, fmt.Sprintf("cost %s (limit %s per session)", usd(s.CostUSD), usd(r.MaxSessionUSD)))
	}
	if s.OverRate {
		why = append(why, fmt.Sprintf("used %s tokens per hour (limit %s)", compact(s.TokensPerHour), compact(r.MaxTokensPerHour)))
	}
	tool := toolName(s.Tool)
	title := fmt.Sprintf("Runaway session: %s's %s session %s", s.Person, tool, strings.Join(why, " and "))
	if s.Person == "" {
		title = fmt.Sprintf("Runaway session: an unassigned %s session %s", tool, strings.Join(why, " and "))
	}
	where := ""
	if s.Repo != "" {
		where = " in " + s.Repo
	}
	text := fmt.Sprintf("Session%s, active %s to %s UTC: %s tokens, %s. Session cost is before reconciliation with vendor billing.",
		where, s.FirstSeen.Format("2006-01-02 15:04"), s.LastSeen.Format("15:04"), compact(s.TotalTokens), usd(s.CostUSD))
	return store.AlertClaim{
		Kind: store.AlertRunaway, RefID: s.RefID(), PeriodKey: "session",
		Title: title, Text: text, Channels: r.Channels,
		Data: map[string]any{
			"source": s.Source, "session_id": s.SessionID, "tool": s.Tool, "repo": s.Repo, "person": s.Person,
			"first_seen_at": s.FirstSeen.Format(time.RFC3339), "last_seen_at": s.LastSeen.Format(time.RFC3339),
			"total_tokens": s.TotalTokens, "tokens_per_hour": s.TokensPerHour, "cost_usd": s.CostUSD,
			"over_cost": s.OverCost, "over_rate": s.OverRate,
		},
	}
}

var toolNames = map[string]string{
	"claude_code": "Claude Code", "codex": "Codex", "antigravity": "Antigravity", "opencode": "OpenCode",
	"cursor": "Cursor", "copilot": "GitHub Copilot", "gemini_cli": "Gemini CLI",
}

// toolName is a tool as people know it; the web app uses the same names.
func toolName(tool string) string {
	if n, ok := toolNames[tool]; ok {
		return n
	}
	return tool
}

// usd formats a decimal string as dollars with cents and thousands separators: "$1,234.50".
func usd(amount string) string {
	r, ok := new(big.Rat).SetString(amount)
	if !ok {
		return "$" + amount
	}
	s := r.FloatString(2)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	var b strings.Builder
	for i, c := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	out := "$" + b.String() + "." + frac
	if neg {
		out = "-" + out
	}
	return out
}

// compact writes a token count briefly: 950, 12.3K, 4.5M, 1.2B.
func compact(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return trimFloat(float64(n)/1e9) + "B"
	case n >= 1_000_000:
		return trimFloat(float64(n)/1e6) + "M"
	case n >= 1_000:
		return trimFloat(float64(n)/1e3) + "K"
	}
	return fmt.Sprint(n)
}

func trimFloat(f float64) string {
	s := fmt.Sprintf("%.1f", f)
	return strings.TrimSuffix(s, ".0")
}

func trimPercent(p float64) string {
	s := fmt.Sprintf("%.1f", p)
	return strings.TrimSuffix(s, ".0")
}
