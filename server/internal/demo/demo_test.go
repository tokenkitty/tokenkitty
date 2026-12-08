package demo

import (
	"context"
	"errors"
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/pricing"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

var testNow = time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)

// planMonthly is each plan's monthly fee in pricing.yaml, restated here so the test
// does not depend on the code it checks.
var planMonthly = map[string]float64{"claude_team_premium": 125, "claude_team_standard": 25, "claude_max_5x": 100, "chatgpt_plus": 20}

func newGen(seed uint64) *gen {
	return &gen{rng: rand.New(rand.NewPCG(seed, seed*0x9E3779B97F4A7C15+1)), prices: pricing.Default(), now: testNow}
}

func generate(seed uint64, days int) (*gen, map[string][]event.UsageEvent, []event.ImportedEvent) {
	g := newGen(seed)
	local, imported := g.usage(testNow.Truncate(24*time.Hour).AddDate(0, 0, -(days-1)), days)
	return g, local, imported
}

func TestGeneratedEventsAreValid(t *testing.T) {
	_, local, imported := generate(1, 30)

	n := 0
	for login, evs := range local {
		for _, e := range evs {
			n++
			if err := e.Validate(); err != nil {
				t.Fatalf("%s: invalid local event %+v: %v", login, e, err)
			}
			if e.OccurredAt.After(testNow) {
				t.Fatalf("%s: event after the end of the data: %v", login, e.OccurredAt)
			}
		}
	}
	for _, e := range imported {
		n++
		if err := e.Validate(); err != nil {
			t.Fatalf("invalid imported event %+v: %v", e, err)
		}
		if !strings.HasSuffix(e.Actor.Email, "@acme.example") {
			t.Fatalf("imported event for %q: demo emails must use the reserved acme.example domain", e.Actor.Email)
		}
		if e.OccurredAt.After(testNow) {
			t.Fatalf("imported event after the end of the data: %v", e.OccurredAt)
		}
	}
	if n < 5000 {
		t.Errorf("generated only %d events in 30 days", n)
	}
}

func TestDeveloperDataIsInvented(t *testing.T) {
	for _, d := range devs {
		if !strings.HasSuffix(d.email, "@acme.example") {
			t.Errorf("%s uses %q: demo people must use the reserved acme.example domain", d.name, d.email)
		}
		for _, r := range d.repos {
			if !strings.HasPrefix(r, "github.com/acme/") {
				t.Errorf("%s works in %q: demo repositories must belong to acme", d.name, r)
			}
		}
	}
}

func TestCoverage(t *testing.T) {
	_, local, imported := generate(1, 30)

	tools := map[event.Tool]bool{}
	for _, evs := range local {
		for _, e := range evs {
			tools[e.Tool] = true
		}
	}
	sources := map[event.Source]bool{}
	graceTools := map[event.Tool]bool{}
	for _, e := range imported {
		sources[e.Source] = true
		if e.Actor.Email == "grace.liu@acme.example" {
			graceTools[e.Tool] = true
		}
	}
	for _, e := range local["graceliu"] {
		graceTools[e.Tool] = true
	}

	tests := []struct {
		name string
		ok   bool
	}{
		{"claude code is read locally", tools[event.ToolClaudeCode]},
		{"codex is read locally", tools[event.ToolCodex]},
		{"opencode is read locally", tools[event.ToolOpenCode]},
		{"antigravity is read locally", tools[event.ToolAntigravity]},
		{"anthropic is imported", sources[event.SourceAnthropicAPI]},
		{"cursor is imported", sources[event.SourceCursorAPI]},
		{"copilot is imported", sources[event.SourceCopilotAPI]},
		{"grace uses claude code", graceTools[event.ToolClaudeCode]},
		{"grace uses codex", graceTools[event.ToolCodex]},
		{"grace uses antigravity", graceTools[event.ToolAntigravity]},
		{"grace uses cursor", graceTools[event.ToolCursor]},
	}
	for _, tt := range tests {
		if !tt.ok {
			t.Errorf("%s: no", tt.name)
		}
	}
}

func TestDeterministic(t *testing.T) {
	_, a, ai := generate(7, 20)
	_, b, bi := generate(7, 20)
	_, c, _ := generate(8, 20)

	ids := func(m map[string][]event.UsageEvent) string {
		var sb strings.Builder
		for _, d := range devs {
			for _, e := range m[d.login] {
				sb.WriteString(e.EventID)
			}
		}
		return sb.String()
	}
	if ids(a) != ids(b) || len(ai) != len(bi) {
		t.Error("the same seed produced different data")
	}
	if ids(a) == ids(c) {
		t.Error("a different seed produced the same data")
	}
}

func TestRunawaySessionBreaksTheRule(t *testing.T) {
	g, local, _ := generate(1, 30)

	cost := map[string]event.Money{}
	turns := map[string]int{}
	for _, e := range local["inescosta"] {
		cost[e.SessionID] += g.cost(e)
		turns[e.SessionID]++
	}
	var top string
	for s, c := range cost {
		if c > cost[top] {
			top = s
		}
	}
	limit := event.Money(50 * 1_000_000)
	if cost[top] <= limit {
		t.Fatalf("the most expensive session costs %d micro-dollars, not over the $50 rule", cost[top])
	}
	for login, evs := range local {
		other := map[string]event.Money{}
		for _, e := range evs {
			other[e.SessionID] += g.cost(e)
		}
		for s, c := range other {
			if s != top && c > limit {
				t.Errorf("%s has a second session over the rule (%d): only one should break it", login, c)
			}
		}
	}
	if turns[top] < 50 {
		t.Errorf("the runaway session has only %d responses; it should look like a long agent loop", turns[top])
	}
}

// testStore opens a fresh, migrated test database with an empty organization.
func testStore(t *testing.T) *store.Store {
	t.Helper()
	url := os.Getenv("TOKENKITTY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("TOKENKITTY_TEST_DATABASE_URL not set")
	}
	if err := store.MigrateDown(url); err != nil {
		t.Fatal(err)
	}
	if err := store.MigrateUp(url); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	db, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	org, _, err := store.EnsureOrg(ctx, db, "Acme Robotics", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	return store.New(db, org.ID, pricing.Default())
}

func TestSeed(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()

	sum, err := Seed(ctx, st, Options{Now: testNow, Days: 14, Seed: 1})
	if err != nil {
		t.Fatal(err)
	}
	prs := 0
	for _, n := range prCounts {
		prs += n
	}
	devices := 0
	for _, d := range devs {
		devices += d.devices
	}
	tests := []struct {
		name      string
		got, want int
	}{
		{"teams", sum.Teams, 3},
		{"people", sum.People, len(devs)},
		{"devices", sum.Devices, devices},
		{"pull requests", sum.PullRequests, prs},
		{"budgets", sum.Budgets, 4},
	}
	for _, tt := range tests {
		if tt.got != tt.want {
			t.Errorf("%s = %d, want %d", tt.name, tt.got, tt.want)
		}
	}
	if sum.LocalEvents < 1000 || sum.ImportedEvents < 100 {
		t.Errorf("only %d local and %d imported events", sum.LocalEvents, sum.ImportedEvents)
	}

	people, err := st.ListPeople(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(people) != len(devs) {
		t.Fatalf("%d people stored, want %d", len(people), len(devs))
	}
	for _, p := range people {
		if p.TeamID == "" {
			t.Errorf("%s is in no team", p.DisplayName)
		}
		if p.Actors == 0 {
			t.Errorf("%s has no linked identities: devices and vendor accounts should link by email", p.DisplayName)
		}
	}
	// vendor rows and pull-request authors all found their person by email or login
	left, err := st.ListActors(ctx, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range left {
		t.Errorf("unassigned identity %s %s: the demo should leave nothing on the Unassigned page", a.Kind, a.Value)
	}

	// a team's budget must at least cover the plan fees of its people: sized without
	// the fees (as it once was, before plan prices were loaded) it is over budget at once
	budgets, err := st.ListBudgets(ctx)
	if err != nil {
		t.Fatal(err)
	}
	fees := map[string]float64{}
	for _, d := range devs {
		for _, u := range d.local {
			fees[d.team] += planMonthly[u.plan]
		}
	}
	checked := 0
	for _, b := range budgets {
		if b.Scope != store.ScopeTeam {
			continue
		}
		amount, err := strconv.ParseFloat(b.AmountUSD, 64)
		if err != nil {
			t.Fatal(err)
		}
		if want := fees[b.ScopeLabel]; amount < want {
			t.Errorf("%s budget $%.0f is below its people's plan fees $%.0f", b.ScopeLabel, amount, want)
		}
		checked++
	}
	if checked != 3 {
		t.Errorf("checked %d team budgets, want 3", checked)
	}

	rule, err := st.GetRunawayRule(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if rule.MaxSessionUSD != RunawayRuleUSD {
		t.Errorf("runaway rule = %q, want %q", rule.MaxSessionUSD, RunawayRuleUSD)
	}
}

func TestSeedRefusesANonEmptyDatabase(t *testing.T) {
	tests := []struct {
		name string
		prep func(context.Context, *store.Store) error
	}{
		{"a team exists", func(ctx context.Context, st *store.Store) error {
			n := "Existing"
			_, err := st.CreateTeam(ctx, "", store.TeamInput{Name: &n})
			return err
		}},
		{"a person exists", func(ctx context.Context, st *store.Store) error {
			n, e, a := "Real Person", "real@example.com", true
			_, err := st.CreatePerson(ctx, "", store.PersonInput{DisplayName: &n, PrimaryEmail: &e, Active: &a})
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := testStore(t)
			ctx := context.Background()
			if err := tt.prep(ctx, st); err != nil {
				t.Fatal(err)
			}
			if _, err := Seed(ctx, st, Options{Now: testNow, Days: 14}); !errors.Is(err, ErrNotEmpty) {
				t.Fatalf("err = %v, want ErrNotEmpty", err)
			}
			// nothing of the demo was written
			teams, err := st.ListTeams(ctx)
			if err != nil {
				t.Fatal(err)
			}
			for _, tm := range teams {
				if tm.Name == "Platform" {
					t.Error("the demo wrote a team although it refused")
				}
			}
		})
	}
}

func TestSeedTwiceIsRefused(t *testing.T) {
	st := testStore(t)
	ctx := context.Background()
	if _, err := Seed(ctx, st, Options{Now: testNow, Days: 7}); err != nil {
		t.Fatal(err)
	}
	if _, err := Seed(ctx, st, Options{Now: testNow, Days: 7}); !errors.Is(err, ErrNotEmpty) {
		t.Fatalf("second run: err = %v, want ErrNotEmpty", err)
	}
}
