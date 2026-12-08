// Package demo fills an empty database with synthetic usage for a made-up
// company, so the dashboard can be tried, screenshotted and demonstrated
// without any real data (M5.4).
//
// Everything here is invented: the company, the people (all at the reserved
// domain acme.example), the repositories and the numbers. The data goes
// through the same store functions that real collectors and importers use, so
// the dashboard shows exactly what real data would. The seed is deterministic:
// the same seed on the same day produces the same data.
package demo

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/internal/id"
	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/pricing"
	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// ErrNotEmpty means the database already has people, teams or devices. The demo
// only fills an empty database, so it can never mix invented data into real data.
var ErrNotEmpty = errors.New("the database already has people, teams or devices: the demo only fills an empty one")

// Options control what is generated.
type Options struct {
	Now  time.Time // the end of the data; the current time when zero
	Days int       // how many days back to generate; 60 when zero
	Seed uint64    // the random seed; 1 when zero
	Out  io.Writer // progress messages; none when nil
}

// Summary says what was created.
type Summary struct {
	Teams, People, Devices int
	LocalEvents            int
	ImportedEvents         int
	PullRequests           int
	Budgets                int
	RunawaySessionUSD      string // the cost of the one session that breaks the runaway rule
}

const (
	collectorVersion = "0.1.0"
	runawayTarget    = 85 * event.Money(1_000_000) // the runaway session grows until it costs this much
	// RunawayRuleUSD is the session cost limit the demo sets; the demo's one runaway session exceeds it.
	RunawayRuleUSD = "50.00"
	ingestBatch    = 500
	// activity scales every developer's sessions per day.
	activity = 1.8
)

// use is one way a developer uses a tool on their own machine.
type use struct {
	tool    event.Tool
	billing event.BillingMode
	plan    string
	rate    float64 // sessions per working day
	turns   int     // mean model responses per session
}

// dev is one invented developer.
type dev struct {
	name, email, login, team, os string
	repos                        []string
	local                        []use
	cursor                       float64 // Cursor requests per working day, imported from the team's admin API
	copilot                      bool    // GitHub Copilot daily usage, imported from billing
	anthropicAPI                 bool    // Claude Code runs on an API key: billed, and imported from Anthropic
	devices                      int
}

func cc(b event.BillingMode, plan string, rate float64) use {
	return use{tool: event.ToolClaudeCode, billing: b, plan: plan, rate: rate, turns: 40}
}
func cx(b event.BillingMode, plan string, rate float64) use {
	return use{tool: event.ToolCodex, billing: b, plan: plan, rate: rate, turns: 34}
}
func oc(rate float64) use {
	return use{tool: event.ToolOpenCode, billing: event.BillingUnknown, rate: rate, turns: 28}
}
func ag(rate float64) use {
	return use{tool: event.ToolAntigravity, billing: event.BillingSubscription, rate: rate, turns: 34}
}

var (
	seat      = event.BillingSeat
	sub       = event.BillingSubscription
	unknown   = event.BillingUnknown
	repoAPI   = "github.com/acme/api"
	repoInfra = "github.com/acme/infra"
	repoWeb   = "github.com/acme/web"
	repoMob   = "github.com/acme/mobile"
	repoDocs  = "github.com/acme/docs"
	repoPipes = "github.com/acme/data-pipelines"
	repoML    = "github.com/acme/ml-models"
)

// devs is the invented company: three teams, twelve developers.
var devs = []dev{
	// Platform
	{name: "Ana Okafor", email: "ana.okafor@acme.example", login: "anaokafor", team: "Platform", os: "darwin", devices: 2,
		repos: []string{repoAPI, repoInfra}, local: []use{cc(seat, "claude_team_premium", 3.2), cx(sub, "chatgpt_plus", 1.2)}},
	{name: "Ben Larsen", email: "ben.larsen@acme.example", login: "benlarsen", team: "Platform", os: "linux", devices: 1,
		repos: []string{repoAPI, repoInfra}, local: []use{cc(seat, "claude_team_standard", 2.4), oc(1.0)}, copilot: true},
	{name: "Chidi Nwosu", email: "chidi.nwosu@acme.example", login: "chidinwosu", team: "Platform", os: "windows", devices: 1,
		repos: []string{repoInfra, repoAPI}, local: []use{cc(seat, "claude_team_standard", 2.0), ag(1.2)}},
	{name: "Dara Kim", email: "dara.kim@acme.example", login: "darakim", team: "Platform", os: "darwin", devices: 1,
		repos: []string{repoAPI}, local: []use{cx(sub, "chatgpt_plus", 1.6), oc(0.6)}},
	// Product
	{name: "Elif Demir", email: "elif.demir@acme.example", login: "elifdemir", team: "Product", os: "darwin", devices: 1,
		repos: []string{repoWeb, repoMob}, local: []use{cc(sub, "claude_max_5x", 3.0), oc(0.9)}, cursor: 14},
	{name: "Farid Haddad", email: "farid.haddad@acme.example", login: "faridhaddad", team: "Product", os: "windows", devices: 1,
		repos: []string{repoWeb, repoDocs}, local: []use{oc(1.4)}, cursor: 22, copilot: true},
	{name: "Grace Liu", email: "grace.liu@acme.example", login: "graceliu", team: "Product", os: "darwin", devices: 1,
		repos: []string{repoWeb, repoMob, repoDocs}, local: []use{cc(seat, "claude_team_standard", 2.2), cx(sub, "chatgpt_plus", 1.4), ag(1.0)}, cursor: 9},
	{name: "Hugo Martin", email: "hugo.martin@acme.example", login: "hugomartin", team: "Product", os: "linux", devices: 1,
		repos: []string{repoMob, repoWeb}, local: []use{cx(sub, "chatgpt_plus", 0.7), oc(1.0)}, copilot: true},
	// Data
	{name: "Ines Costa", email: "ines.costa@acme.example", login: "inescosta", team: "Data", os: "linux", devices: 1,
		repos: []string{repoPipes, repoML}, local: []use{cc(unknown, "", 3.0), oc(0.8)}, anthropicAPI: true},
	{name: "Jon Park", email: "jon.park@acme.example", login: "jonpark", team: "Data", os: "darwin", devices: 1,
		repos: []string{repoPipes, repoML}, local: []use{cc(unknown, "", 2.2), cx(unknown, "", 0.9)}, anthropicAPI: true},
	{name: "Kavya Rao", email: "kavya.rao@acme.example", login: "kavyarao", team: "Data", os: "windows", devices: 1,
		repos: []string{repoML, repoPipes}, local: []use{cc(unknown, "", 1.8), ag(0.9)}, anthropicAPI: true},
	{name: "Leo Novak", email: "leo.novak@acme.example", login: "leonovak", team: "Data", os: "linux", devices: 1,
		repos: []string{repoPipes}, local: []use{cx(sub, "chatgpt_plus", 1.3), oc(1.1)}},
}

// prCounts is how many pull requests were merged per repository over the period.
var prCounts = map[string]int{repoAPI: 30, repoInfra: 10, repoWeb: 26, repoMob: 14, repoDocs: 6, repoPipes: 18, repoML: 8}

type model struct {
	id       string
	provider event.Provider
	weight   int
}

var toolModels = map[event.Tool][]model{
	event.ToolClaudeCode:  {{"claude-sonnet-5-5", event.ProviderAnthropic, 60}, {"claude-opus-5-5", event.ProviderAnthropic, 25}, {"claude-haiku-5-5", event.ProviderAnthropic, 15}},
	event.ToolCodex:       {{"gpt-5.5", event.ProviderOpenAI, 55}, {"gpt-5.4", event.ProviderOpenAI, 35}, {"gpt-5.4-mini", event.ProviderOpenAI, 10}},
	event.ToolOpenCode:    {{"claude-sonnet-5-5", event.ProviderAnthropic, 45}, {"gpt-5.4", event.ProviderOpenAI, 35}, {"claude-haiku-5-5", event.ProviderAnthropic, 20}},
	event.ToolAntigravity: {{"claude-sonnet-5", event.ProviderAnthropic, 70}, {"claude-opus-5", event.ProviderAnthropic, 30}},
	event.ToolCursor:      {{"claude-sonnet-5-5", event.ProviderAnthropic, 60}, {"gpt-5.5", event.ProviderOpenAI, 40}},
	event.ToolCopilot:     {{"gpt-5.5", event.ProviderOpenAI, 50}, {"claude-sonnet-5-5", event.ProviderAnthropic, 50}},
}

var toolSource = map[event.Tool]event.Source{
	event.ToolClaudeCode:  event.SourceClaudeCodeLocal,
	event.ToolCodex:       event.SourceCodexLocal,
	event.ToolOpenCode:    event.SourceOpenCodeLocal,
	event.ToolAntigravity: event.SourceAntigravityLocal,
}

var toolVersion = map[event.Tool]string{
	event.ToolClaudeCode:  "2.1.250",
	event.ToolCodex:       "0.169.0",
	event.ToolOpenCode:    "1.17.9",
	event.ToolAntigravity: "1.4.2",
}

type gen struct {
	rng    *rand.Rand
	prices *pricing.Table
	now    time.Time
}

func (g *gen) pick(ms []model) model {
	total := 0
	for _, m := range ms {
		total += m.weight
	}
	n := g.rng.IntN(total)
	for _, m := range ms {
		if n < m.weight {
			return m
		}
		n -= m.weight
	}
	return ms[0]
}

func (g *gen) repo(d dev) string {
	switch n := g.rng.IntN(100); {
	case n < 58 || len(d.repos) == 1:
		return d.repos[0]
	case n < 92 || len(d.repos) == 2:
		return d.repos[1]
	default:
		return d.repos[len(d.repos)-1]
	}
}

// cost is the money an event is worth: the reported cost, else our estimate.
func (g *gen) cost(e event.UsageEvent) event.Money {
	if e.CostReportedUSD != nil {
		return *e.CostReportedUSD
	}
	m, _ := g.prices.Estimate(e.Model, e.OccurredAt, e.Tokens)
	return m
}

// tokens makes the counts for response i of a session. The cache grows as the
// conversation does, which is what real sessions look like.
func (g *gen) tokens(tool event.Tool, i int, base, step, ceiling int64) event.Tokens {
	out := int64(math.Exp(6.1 + g.rng.NormFloat64()*0.9))
	out = min(max(out, 20), 8000)
	t := event.Tokens{
		Input:     2 + g.rng.Int64N(30),
		Output:    out,
		CacheRead: min(ceiling, base+int64(i)*step),
	}
	if g.rng.Float64() < 0.22 {
		t.CacheWrite = 400 + g.rng.Int64N(5600)
		if tool == event.ToolClaudeCode && g.rng.Float64() < 0.4 {
			t.CacheWrite1h = t.CacheWrite
		}
	}
	if tool == event.ToolCodex {
		t.Input = 200 + g.rng.Int64N(2800)
		t.Reasoning = out * 35 / 100
	}
	return t
}

// session returns the responses of one session that started at start. Responses
// after the end of the data are dropped.
func (g *gen) session(d dev, u use, start time.Time, turns int) []event.UsageEvent {
	m := g.pick(toolModels[u.tool])
	sessionID := fmt.Sprintf("%016x", g.rng.Uint64())
	repo := g.repo(d)
	base := 20000 + g.rng.Int64N(30000)
	step := 3000 + g.rng.Int64N(3000)
	ceiling := 120000 + g.rng.Int64N(80000)
	var out []event.UsageEvent
	at := start
	for i := 0; i < turns; i++ {
		if at.After(g.now) {
			break
		}
		e := event.UsageEvent{
			EventID:          event.LocalID(toolSource[u.tool], sessionID, fmt.Sprintf("t%d", i)),
			Source:           toolSource[u.tool],
			Tool:             u.tool,
			Origin:           event.OriginLocal,
			Granularity:      event.GranularityTurn,
			OccurredAt:       at,
			SessionID:        sessionID,
			Repo:             repo,
			Model:            m.id,
			Provider:         m.provider,
			Tokens:           g.tokens(u.tool, i, base, step, ceiling),
			Requests:         1,
			BillingMode:      u.billing,
			Plan:             u.plan,
			CollectorVersion: collectorVersion,
			SourceVersion:    toolVersion[u.tool],
		}
		out = append(out, e)
		at = at.Add(time.Duration(15+g.rng.IntN(135)) * time.Second)
	}
	return out
}

// runaway is the one session that breaks the runaway rule: a long agent loop on
// a large model that keeps growing until it is worth runawayTarget.
func (g *gen) runaway() []event.UsageEvent {
	m := model{"claude-opus-5-5", event.ProviderAnthropic, 1}
	sessionID := fmt.Sprintf("%016x", g.rng.Uint64())
	const gap = 80 * time.Second
	var out []event.UsageEvent
	var total event.Money
	for i := 0; total < runawayTarget; i++ {
		e := event.UsageEvent{
			EventID:     event.LocalID(event.SourceClaudeCodeLocal, sessionID, fmt.Sprintf("t%d", i)),
			Source:      event.SourceClaudeCodeLocal,
			Tool:        event.ToolClaudeCode,
			Origin:      event.OriginLocal,
			Granularity: event.GranularityTurn,
			OccurredAt:  g.now, SessionID: sessionID, Repo: repoML,
			Model: m.id, Provider: m.provider, Requests: 1, BillingMode: unknown,
			Tokens: event.Tokens{
				Input: 20, Output: 4000 + g.rng.Int64N(3000),
				CacheRead:  min(190000, 60000+int64(i)*2500),
				CacheWrite: 3000 + g.rng.Int64N(3000), CacheWrite1h: 3000,
			},
			CollectorVersion: collectorVersion, SourceVersion: toolVersion[event.ToolClaudeCode],
		}
		e.Tokens.CacheWrite1h = min(e.Tokens.CacheWrite1h, e.Tokens.CacheWrite)
		total += g.cost(e)
		out = append(out, e)
	}
	// the session is sized first, then placed so that it ended an hour ago
	start := g.now.Add(-time.Hour - time.Duration(len(out))*gap).Truncate(time.Second)
	for i := range out {
		out[i].OccurredAt = start.Add(time.Duration(i) * gap)
	}
	return out
}

// Seed fills an empty database. It returns ErrNotEmpty when the database has
// people, teams or devices.
func Seed(ctx context.Context, st *store.Store, opts Options) (Summary, error) {
	if opts.Now.IsZero() {
		opts.Now = time.Now()
	}
	if opts.Days <= 0 {
		opts.Days = 60
	}
	if opts.Seed == 0 {
		opts.Seed = 1
	}
	say := func(format string, args ...any) {
		if opts.Out != nil {
			fmt.Fprintf(opts.Out, format+"\n", args...)
		}
	}
	if err := ensureEmpty(ctx, st); err != nil {
		return Summary{}, err
	}
	// the server does this at start-up; without it plan fees would be missing from the
	// cost the budgets are sized from
	if err := st.SyncPlanPrices(ctx); err != nil {
		return Summary{}, fmt.Errorf("load plan prices: %w", err)
	}
	g := &gen{
		rng:    rand.New(rand.NewPCG(opts.Seed, opts.Seed*0x9E3779B97F4A7C15+1)), // #nosec G404 -- invented data must be reproducible from a seed; nothing here is secret
		prices: pricing.Default(),
		now:    opts.Now.UTC().Truncate(time.Second),
	}
	var sum Summary

	// teams and people
	teams := map[string]string{}
	for _, name := range []string{"Platform", "Product", "Data"} {
		n := name
		t, err := st.CreateTeam(ctx, "", store.TeamInput{Name: &n})
		if err != nil {
			return sum, fmt.Errorf("create team %s: %w", name, err)
		}
		teams[name] = t.ID
		sum.Teams++
	}
	people := map[string]string{} // login -> person id
	for _, d := range devs {
		name, email, teamID, active := d.name, d.email, teams[d.team], true
		p, err := st.CreatePerson(ctx, "", store.PersonInput{DisplayName: &name, PrimaryEmail: &email, TeamID: &teamID, Active: &active})
		if err != nil {
			return sum, fmt.Errorf("create person %s: %w", d.name, err)
		}
		people[d.login] = p.ID
		sum.People++
	}
	say("Created %d teams and %d people.", sum.Teams, sum.People)

	// devices: each is enrolled with a throwaway token that nobody keeps
	code := auth.Hash("demo-" + id.New())
	ec, err := st.CreateEnrollCode(ctx, code, "demo data", 0, time.Hour)
	if err != nil {
		return sum, err
	}
	devices := map[string][]store.Device{} // login -> devices
	for _, d := range devs {
		for n := 0; n < d.devices; n++ {
			tokenHash := auth.Hash("demo-token-" + id.New())
			if _, err := st.Enroll(ctx, store.EnrollInput{
				CodeHash: code, Email: d.email, TokenHash: tokenHash,
				HostnameHash: fmt.Sprintf("%064x", g.rng.Uint64()), OS: d.os, CollectorVersion: collectorVersion,
			}); err != nil {
				return sum, fmt.Errorf("enroll a device for %s: %w", d.name, err)
			}
			dv, err := st.DeviceByTokenHash(ctx, tokenHash)
			if err != nil {
				return sum, err
			}
			devices[d.login] = append(devices[d.login], dv)
			sum.Devices++
		}
	}
	if err := st.RevokeEnrollCode(ctx, ec.ID); err != nil {
		return sum, err
	}
	say("Enrolled %d devices.", sum.Devices)

	// usage over the period
	first := g.now.Truncate(24*time.Hour).AddDate(0, 0, -(opts.Days - 1))
	local, imported := g.usage(first, opts.Days)

	// ingest local events, by device
	for _, d := range devs {
		evs := local[d.login]
		sort.Slice(evs, func(i, j int) bool { return evs[i].OccurredAt.Before(evs[j].OccurredAt) })
		byDevice := make([][]event.UsageEvent, len(devices[d.login]))
		for _, e := range evs {
			k := e.OccurredAt.YearDay() % len(byDevice) // a laptop and a desktop share the work, by day
			byDevice[k] = append(byDevice[k], e)
		}
		for k, list := range byDevice {
			for len(list) > 0 {
				n := min(ingestBatch, len(list))
				res, err := st.Ingest(ctx, devices[d.login][k], list[:n])
				if err != nil {
					return sum, fmt.Errorf("ingest events of %s: %w", d.name, err)
				}
				sum.LocalEvents += res.Accepted
				list = list[n:]
			}
		}
		say("  %-13s %6d local events", d.name, len(evs))
	}
	for len(imported) > 0 {
		n := min(1000, len(imported))
		res, err := st.IngestImported(ctx, imported[:n])
		if err != nil {
			return sum, fmt.Errorf("ingest vendor events: %w", err)
		}
		if res.Rejected > 0 {
			return sum, fmt.Errorf("%d vendor events were rejected as invalid", res.Rejected)
		}
		sum.ImportedEvents += res.Accepted
		imported = imported[n:]
	}
	say("Imported %d rows from the vendors' admin APIs.", sum.ImportedEvents)

	// pull requests, linked to their authors
	n, err := g.pullRequests(ctx, st, first, opts.Days, people)
	if err != nil {
		return sum, err
	}
	sum.PullRequests = n
	say("Saved %d merged pull requests.", n)

	// budgets and the runaway rule, sized from what was generated
	budgets, err := g.budgets(ctx, st, teams)
	if err != nil {
		return sum, err
	}
	sum.Budgets = budgets
	if _, err := st.SetRunawayRule(ctx, "", store.RunawayRule{MaxSessionUSD: RunawayRuleUSD}); err != nil {
		return sum, fmt.Errorf("set the runaway rule: %w", err)
	}
	sum.RunawaySessionUSD = fmt.Sprintf("%.2f", float64(runawayTarget)/1e6)
	return sum, nil
}

// usage generates the whole period: each developer's local events by login, and
// the rows the vendors' admin APIs would report. It touches no database.
func (g *gen) usage(first time.Time, days int) (local map[string][]event.UsageEvent, imported []event.ImportedEvent) {
	local = map[string][]event.UsageEvent{} // login -> events
	for _, d := range devs {
		var cursorRows []event.ImportedEvent
		for i := 0; i < days; i++ {
			day := first.AddDate(0, 0, i)
			factor := 0.75 + 0.5*float64(i)/float64(max(days-1, 1)) // usage grows over the period
			if wd := day.Weekday(); wd == time.Saturday || wd == time.Sunday {
				factor *= 0.1
			} else if g.rng.Float64() < 0.06 {
				continue // a day off
			}
			for _, u := range d.local {
				lambda := u.rate * factor * activity
				n := int(lambda)
				if g.rng.Float64() < lambda-float64(n) {
					n++
				}
				for ; n > 0; n-- {
					turns := min(3+int(math.Round(-math.Log(1-g.rng.Float64())*float64(u.turns))), 160)
					start := day.Add(time.Duration(8+g.rng.IntN(11))*time.Hour + time.Duration(g.rng.IntN(60))*time.Minute)
					local[d.login] = append(local[d.login], g.session(d, u, start, turns)...)
				}
			}
			if d.cursor > 0 {
				cursorRows = append(cursorRows, g.cursorDay(d, day, d.cursor*factor)...)
			}
			if d.copilot {
				imported = append(imported, g.copilotDay(d, day, factor)...)
			}
		}
		if d.login == "inescosta" {
			local[d.login] = append(local[d.login], g.runaway()...)
		}
		imported = append(imported, cursorRows...)
		if d.anthropicAPI {
			imported = append(imported, g.anthropicHours(d, local[d.login])...)
		}
	}
	return local, imported
}

func ensureEmpty(ctx context.Context, st *store.Store) error {
	people, err := st.ListPeople(ctx)
	if err != nil {
		return err
	}
	teams, err := st.ListTeams(ctx)
	if err != nil {
		return err
	}
	devices, err := st.ListDevices(ctx)
	if err != nil {
		return err
	}
	if len(people) > 0 || len(teams) > 0 || len(devices) > 0 {
		return ErrNotEmpty
	}
	return nil
}

// cursorDay makes a developer's Cursor requests for one day, as the team Admin
// API reports them: one row per request, charged to the team.
func (g *gen) cursorDay(d dev, day time.Time, rate float64) []event.ImportedEvent {
	n := int(rate)
	if g.rng.Float64() < rate-float64(n) {
		n++
	}
	var out []event.ImportedEvent
	conv := fmt.Sprintf("%016x", g.rng.Uint64())
	at := day.Add(time.Duration(9+g.rng.IntN(8)) * time.Hour)
	for i := 0; i < n; i++ {
		if i%6 == 0 {
			conv = fmt.Sprintf("%016x", g.rng.Uint64())
		}
		at = at.Add(time.Duration(2+g.rng.IntN(25)) * time.Minute)
		if at.After(g.now) {
			break
		}
		m := g.pick(toolModels[event.ToolCursor])
		e := event.UsageEvent{
			EventID:     event.TurnID(event.SourceCursorAPI, fmt.Sprintf("%s|%d|%s", d.email, at.UnixMilli(), conv)),
			Source:      event.SourceCursorAPI,
			Tool:        event.ToolCursor,
			Origin:      event.OriginAPI,
			Granularity: event.GranularityTurn,
			OccurredAt:  at.Truncate(time.Second),
			SessionID:   conv,
			Model:       m.id,
			Provider:    m.provider,
			Requests:    1,
			BillingMode: event.BillingAPI,
			Tokens: event.Tokens{
				Input: 1000 + g.rng.Int64N(24000), Output: 200 + g.rng.Int64N(3800),
				CacheRead: g.rng.Int64N(150000), CacheWrite: g.rng.Int64N(6000),
			},
		}
		c, _ := g.prices.Estimate(m.id, e.OccurredAt, e.Tokens)
		e.CostReportedUSD = &c
		out = append(out, event.ImportedEvent{UsageEvent: e, Actor: event.Actor{Email: d.email}})
	}
	return out
}

// copilotDay makes a developer's Copilot AI credit usage for one day, as the
// billing API reports it: one row per model and day.
func (g *gen) copilotDay(d dev, day time.Time, factor float64) []event.ImportedEvent {
	if g.rng.Float64() > 0.85 {
		return nil
	}
	var out []event.ImportedEvent
	for _, m := range toolModels[event.ToolCopilot] {
		if g.rng.Float64() > 0.7 {
			continue
		}
		scale := factor * (0.4 + g.rng.Float64())
		e := event.UsageEvent{
			EventID:     event.AggregateID(event.SourceCopilotAPI, "email:"+d.email, day, m.id+"\x1fai_credits\x1fcopilot"),
			Source:      event.SourceCopilotAPI,
			Tool:        event.ToolCopilot,
			Origin:      event.OriginAPI,
			Granularity: event.GranularityDaily,
			OccurredAt:  day,
			Model:       m.id,
			Provider:    m.provider,
			BillingMode: event.BillingAPI,
			Tokens: event.Tokens{
				Input: int64(250000 * scale), Output: int64(60000 * scale), CacheRead: int64(800000 * scale),
			},
		}
		c, _ := g.prices.Estimate(m.id, day, e.Tokens)
		e.CostReportedUSD = &c
		out = append(out, event.ImportedEvent{UsageEvent: e, Actor: event.Actor{Email: d.email}})
	}
	return out
}

// anthropicHours turns a developer's local Claude Code usage into the hourly rows
// Anthropic's analytics API would report for an API key: the same tokens, with
// the cost Anthropic billed (a little under list price, as a discount would be).
func (g *gen) anthropicHours(d dev, local []event.UsageEvent) []event.ImportedEvent {
	type key struct {
		hour  time.Time
		model string
	}
	sums := map[key]event.Tokens{}
	var keys []key
	for _, e := range local {
		if e.Tool != event.ToolClaudeCode {
			continue
		}
		k := key{e.OccurredAt.Truncate(time.Hour), e.Model}
		if _, ok := sums[k]; !ok {
			keys = append(keys, k)
		}
		t := sums[k]
		t.Input += e.Tokens.Input
		t.Output += e.Tokens.Output
		t.CacheRead += e.Tokens.CacheRead
		t.CacheWrite += e.Tokens.CacheWrite
		t.CacheWrite1h += e.Tokens.CacheWrite1h
		sums[k] = t
	}
	sort.Slice(keys, func(i, j int) bool {
		if !keys[i].hour.Equal(keys[j].hour) {
			return keys[i].hour.Before(keys[j].hour)
		}
		return keys[i].model < keys[j].model
	})
	out := make([]event.ImportedEvent, 0, len(keys))
	for _, k := range keys {
		t := sums[k]
		est, _ := g.prices.Estimate(k.model, k.hour, t)
		billed := event.Money(float64(est) * (0.97 + 0.02*g.rng.Float64()))
		out = append(out, event.ImportedEvent{
			UsageEvent: event.UsageEvent{
				EventID:         event.HourlyID(event.SourceAnthropicAPI, "email:"+d.email, k.hour, "claude_code", k.model),
				Source:          event.SourceAnthropicAPI,
				Tool:            event.ToolClaudeCode,
				Origin:          event.OriginAPI,
				Granularity:     event.GranularityHourly,
				OccurredAt:      k.hour,
				Model:           k.model,
				Provider:        event.ProviderAnthropic,
				Tokens:          t,
				BillingMode:     event.BillingAPI,
				CostReportedUSD: &billed,
			},
			Actor: event.Actor{Email: d.email},
		})
	}
	return out
}

// pullRequests saves merged PRs and maps each author's GitHub login to their person.
func (g *gen) pullRequests(ctx context.Context, st *store.Store, first time.Time, days int, people map[string]string) (int, error) {
	var prs []store.PullRequest
	repos := make([]string, 0, len(prCounts))
	for r := range prCounts {
		repos = append(repos, r)
	}
	sort.Strings(repos)
	for _, repo := range repos {
		var authors []dev
		for _, d := range devs {
			for _, r := range d.repos {
				if r == repo {
					authors = append(authors, d)
					break
				}
			}
		}
		for n := 1; n <= prCounts[repo]; n++ {
			a := authors[g.rng.IntN(len(authors))]
			at := first.Add(time.Duration(g.rng.Int64N(int64(days)*24*60)) * time.Minute)
			if at.After(g.now) {
				at = g.now.Add(-time.Hour)
			}
			prs = append(prs, store.PullRequest{Repo: repo, Number: 100 + n, AuthorLogin: a.login, MergedAt: at})
		}
	}
	saved, err := st.SavePullRequests(ctx, prs)
	if err != nil {
		return 0, fmt.Errorf("save pull requests: %w", err)
	}
	actors, err := st.ListActors(ctx, true)
	if err != nil {
		return saved, err
	}
	for _, a := range actors {
		login, ok := strings.CutPrefix(a.Value, store.GitHubActorValue(""))
		if !ok {
			continue
		}
		if pid, known := people[login]; known {
			if _, err := st.MapActor(ctx, "", a.ID, pid); err != nil {
				return saved, fmt.Errorf("link GitHub login %s: %w", login, err)
			}
		}
	}
	return saved, nil
}

// budgets creates one monthly budget for the organization and one per team,
// sized from what each team really cost over the last 30 days (as the dashboard
// reports it, after vendor billing has replaced local estimates), so the demo
// shows budgets in different states: comfortable, tight and heading over.
func (g *gen) budgets(ctx context.Context, st *store.Store, teams map[string]string) (int, error) {
	rows, err := st.Breakdown(ctx, store.Filter{
		From: g.now.AddDate(0, 0, -29).Format(time.DateOnly), To: g.now.Format(time.DateOnly),
	}, "team", 10)
	if err != nil {
		return 0, fmt.Errorf("read what each team cost: %w", err)
	}
	cost := map[string]float64{}
	for _, r := range rows {
		v, err := strconv.ParseFloat(r.CostRealUSD, 64)
		if err != nil {
			return 0, fmt.Errorf("cost of %s: %w", r.Label, err)
		}
		cost[r.Label] = v
	}
	// what each budget is, as a share of the last 30 days' cost
	factors := []struct {
		team   string
		factor float64
	}{{"Platform", 1.35}, {"Product", 1.00}, {"Data", 1.20}}
	created, total := 0, 0.0
	for _, f := range factors {
		amount := roundTo(cost[f.team]*f.factor, 50)
		total += cost[f.team]
		scope, id, period, usd := store.ScopeTeam, teams[f.team], store.PeriodMonth, fmt.Sprintf("%.2f", amount)
		if _, err := st.CreateBudget(ctx, "", store.BudgetInput{Scope: &scope, ScopeID: &id, Period: &period, AmountUSD: &usd, Thresholds: []int{50, 80, 100}}); err != nil {
			return created, fmt.Errorf("create the %s budget: %w", f.team, err)
		}
		created++
	}
	scope, period, usd := store.ScopeOrg, store.PeriodMonth, fmt.Sprintf("%.2f", roundTo(total*1.15, 100))
	if _, err := st.CreateBudget(ctx, "", store.BudgetInput{Scope: &scope, Period: &period, AmountUSD: &usd, Thresholds: []int{50, 80, 100}}); err != nil {
		return created, fmt.Errorf("create the organization budget: %w", err)
	}
	return created + 1, nil
}

func roundTo(v, step float64) float64 { return math.Max(step, math.Round(v/step)*step) }
