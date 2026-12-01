package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

// day is one usage_daily row for the cost_daily_effective tests.
type day struct {
	actor           string // actor name; see effectiveCase.people
	origin          string // local or api
	tool            string // default claude_code
	date            string // default 2026-11-02
	repo, model     string
	billing         string // default api
	in, out, cr, cw int64
	reported        string // cost_reported_usd
	estimated       string // cost_estimated_usd
	estN, unpricedN int64
}

// effective is one expected cost_daily_effective row. Costs are compared
// rounded to 6 decimal places.
type effective struct {
	person          string // person name, or "actor:<name>" when unassigned
	tool, date      string
	repo, model     string
	billing         string
	cost            string
	basis           string
	apiEquivalent   bool
	in, out, cr, cw int64
	actors          string // actor names, sorted, comma-separated
}

type effectiveCase struct {
	name string
	// people maps each actor name to a person name, or "" for unassigned.
	people map[string]string
	days   []day
	want   []effective
}

func TestCostDailyEffective(t *testing.T) {
	db, _ := testDB(t)
	ctx := context.Background()

	cases := []effectiveCase{
		{
			name:   "local only, estimated",
			people: map[string]string{"laptop": "ana"},
			days: []day{
				{actor: "laptop", origin: "local", repo: "github.com/acme/api", model: "claude-sonnet-4-6", in: 100, out: 50, cr: 1000, cw: 10, estimated: "1.50", estN: 3},
				{actor: "laptop", origin: "local", repo: "github.com/acme/web", model: "claude-sonnet-4-6", in: 40, out: 20, estimated: "0.25", estN: 1},
			},
			want: []effective{
				{person: "ana", repo: "github.com/acme/api", model: "claude-sonnet-4-6", billing: "api", cost: "1.500000", basis: "local_estimated", in: 100, out: 50, cr: 1000, cw: 10, actors: "laptop"},
				{person: "ana", repo: "github.com/acme/web", model: "claude-sonnet-4-6", billing: "api", cost: "0.250000", basis: "local_estimated", in: 40, out: 20, actors: "laptop"},
			},
		},
		{
			name:   "local only, reported by the tool",
			people: map[string]string{"laptop": "ana"},
			days: []day{
				{actor: "laptop", origin: "local", tool: "cursor", repo: "github.com/acme/api", model: "gpt-5.4", in: 10, out: 5, reported: "0.42"},
			},
			want: []effective{
				{person: "ana", tool: "cursor", repo: "github.com/acme/api", model: "gpt-5.4", billing: "api", cost: "0.420000", basis: "local_reported", in: 10, out: 5, actors: "laptop"},
			},
		},
		{
			name:   "local with an unpriced model counts as estimated",
			people: map[string]string{"laptop": "ana"},
			days: []day{
				{actor: "laptop", origin: "local", repo: "github.com/acme/api", model: "mystery-1", in: 10, out: 5, unpricedN: 2},
			},
			want: []effective{
				{person: "ana", repo: "github.com/acme/api", model: "mystery-1", billing: "api", cost: "0.000000", basis: "local_estimated", in: 10, out: 5, actors: "laptop"},
			},
		},
		{
			name:   "API only goes to the API's repo and model",
			people: map[string]string{"ana@acme": "ana"},
			days: []day{
				{actor: "ana@acme", origin: "api", model: "claude-opus-4-6", in: 500, out: 100, reported: "4.00"},
				{actor: "ana@acme", origin: "api", model: "claude-sonnet-4-6", in: 200, out: 40, reported: "1.00"},
			},
			want: []effective{
				{person: "ana", model: "claude-opus-4-6", billing: "api", cost: "4.000000", basis: "api", in: 500, out: 100, actors: "ana@acme"},
				{person: "ana", model: "claude-sonnet-4-6", billing: "api", cost: "1.000000", basis: "api", in: 200, out: 40, actors: "ana@acme"},
			},
		},
		{
			name:   "overlap: API total split by local estimated cost",
			people: map[string]string{"laptop": "ana", "ana@acme": "ana"},
			days: []day{
				{actor: "ana@acme", origin: "api", model: "claude-sonnet-4-6", in: 1000, out: 200, reported: "10.00"},
				{actor: "laptop", origin: "local", repo: "github.com/acme/api", model: "claude-sonnet-4-6", in: 600, out: 100, estimated: "3.00", estN: 2},
				{actor: "laptop", origin: "local", repo: "github.com/acme/web", model: "claude-sonnet-4-6", in: 400, out: 100, estimated: "1.00", estN: 1},
			},
			want: []effective{
				{person: "ana", repo: "github.com/acme/api", model: "claude-sonnet-4-6", billing: "api", cost: "7.500000", basis: "api", in: 600, out: 100, actors: "ana@acme,laptop"},
				{person: "ana", repo: "github.com/acme/web", model: "claude-sonnet-4-6", billing: "api", cost: "2.500000", basis: "api", in: 400, out: 100, actors: "ana@acme,laptop"},
			},
		},
		{
			name:   "overlap with an unpriced local row: split by input + output + cache_write",
			people: map[string]string{"laptop": "ana", "ana@acme": "ana"},
			days: []day{
				{actor: "ana@acme", origin: "api", model: "claude-sonnet-4-6", reported: "9.00"},
				// weight 100+100+100 = 300; the large cache read is left out
				{actor: "laptop", origin: "local", repo: "github.com/acme/api", model: "claude-sonnet-4-6", in: 100, out: 100, cr: 1000000, cw: 100, estimated: "5.00", estN: 1},
				// weight 400+200+0 = 600
				{actor: "laptop", origin: "local", repo: "github.com/acme/web", model: "new-model", in: 400, out: 200, unpricedN: 1},
			},
			want: []effective{
				{person: "ana", repo: "github.com/acme/api", model: "claude-sonnet-4-6", billing: "api", cost: "3.000000", basis: "api", in: 100, out: 100, cr: 1000000, cw: 100, actors: "ana@acme,laptop"},
				{person: "ana", repo: "github.com/acme/web", model: "new-model", billing: "api", cost: "6.000000", basis: "api", in: 400, out: 200, actors: "ana@acme,laptop"},
			},
		},
		{
			name:   "overlap split three ways adds up to the API total",
			people: map[string]string{"laptop": "ana", "ana@acme": "ana"},
			days: []day{
				{actor: "ana@acme", origin: "api", model: "claude-sonnet-4-6", reported: "1.00"},
				{actor: "laptop", origin: "local", repo: "a", model: "m", in: 1, estimated: "1.00", estN: 1},
				{actor: "laptop", origin: "local", repo: "b", model: "m", in: 1, estimated: "1.00", estN: 1},
				{actor: "laptop", origin: "local", repo: "c", model: "m", in: 1, estimated: "1.00", estN: 1},
			},
			want: []effective{
				{person: "ana", repo: "a", model: "m", billing: "api", cost: "0.333333", basis: "api", in: 1, actors: "ana@acme,laptop"},
				{person: "ana", repo: "b", model: "m", billing: "api", cost: "0.333333", basis: "api", in: 1, actors: "ana@acme,laptop"},
				{person: "ana", repo: "c", model: "m", billing: "api", cost: "0.333333", basis: "api", in: 1, actors: "ana@acme,laptop"},
			},
		},
		{
			name:   "overlap where local rows cost nothing: split by tokens",
			people: map[string]string{"laptop": "ana", "ana@acme": "ana"},
			days: []day{
				{actor: "ana@acme", origin: "api", model: "m", reported: "4.00"},
				{actor: "laptop", origin: "local", repo: "a", model: "free", in: 300, estimated: "0", estN: 1},
				{actor: "laptop", origin: "local", repo: "b", model: "free", in: 100, estimated: "0", estN: 1},
			},
			want: []effective{
				{person: "ana", repo: "a", model: "free", billing: "api", cost: "3.000000", basis: "api", in: 300, actors: "ana@acme,laptop"},
				{person: "ana", repo: "b", model: "free", billing: "api", cost: "1.000000", basis: "api", in: 100, actors: "ana@acme,laptop"},
			},
		},
		{
			name:   "API rows with no cost do not replace local cost",
			people: map[string]string{"laptop": "ana", "ana@acme": "ana"},
			days: []day{
				{actor: "ana@acme", origin: "api", model: "m", in: 999, unpricedN: 1},
				{actor: "laptop", origin: "local", repo: "a", model: "m", in: 10, estimated: "0.10", estN: 1},
			},
			want: []effective{
				{person: "ana", repo: "a", model: "m", billing: "api", cost: "0.100000", basis: "local_estimated", in: 10, actors: "laptop"},
			},
		},
		{
			name:   "subscription is API-equivalent, not real cost",
			people: map[string]string{"laptop": "ana"},
			days: []day{
				{actor: "laptop", origin: "local", repo: "a", model: "claude-opus-4-6", billing: "subscription", in: 10, out: 10, estimated: "2.00", estN: 4},
				{actor: "laptop", origin: "local", repo: "a", model: "claude-opus-4-6", billing: "api", in: 1, out: 1, estimated: "0.20", estN: 1},
			},
			want: []effective{
				{person: "ana", repo: "a", model: "claude-opus-4-6", billing: "api", cost: "0.200000", basis: "local_estimated", in: 1, out: 1, actors: "laptop"},
				{person: "ana", repo: "a", model: "claude-opus-4-6", billing: "subscription", cost: "2.000000", basis: "local_estimated", apiEquivalent: true, in: 10, out: 10, actors: "laptop"},
			},
		},
		{
			name:   "API billing modes are kept, local tokens shared between them",
			people: map[string]string{"laptop": "ana", "ana@acme": "ana"},
			days: []day{
				{actor: "ana@acme", origin: "api", model: "m", billing: "api", reported: "6.00"},
				{actor: "ana@acme", origin: "api", model: "m", billing: "subscription", reported: "2.00"},
				{actor: "laptop", origin: "local", repo: "a", model: "m", billing: "unknown", in: 800, out: 400, estimated: "1.00", estN: 1},
			},
			want: []effective{
				{person: "ana", repo: "a", model: "m", billing: "api", cost: "6.000000", basis: "api", in: 600, out: 300, actors: "ana@acme,laptop"},
				{person: "ana", repo: "a", model: "m", billing: "subscription", cost: "2.000000", basis: "api", apiEquivalent: true, in: 200, out: 100, actors: "ana@acme,laptop"},
			},
		},
		{
			name:   "an unassigned API actor is its own pseudo-person",
			people: map[string]string{"laptop": "ana", "key-7": ""},
			days: []day{
				{actor: "key-7", origin: "api", model: "m", in: 100, reported: "5.00"},
				{actor: "laptop", origin: "local", repo: "a", model: "m", in: 100, estimated: "1.00", estN: 1},
			},
			want: []effective{
				{person: "actor:key-7", model: "m", billing: "api", cost: "5.000000", basis: "api", in: 100, actors: "key-7"},
				{person: "ana", repo: "a", model: "m", billing: "api", cost: "1.000000", basis: "local_estimated", in: 100, actors: "laptop"},
			},
		},
		{
			name:   "two unassigned actors are not merged",
			people: map[string]string{"laptop": "", "desktop": ""},
			days: []day{
				{actor: "laptop", origin: "local", repo: "a", model: "m", in: 1, estimated: "1.00", estN: 1},
				{actor: "desktop", origin: "local", repo: "a", model: "m", in: 2, estimated: "2.00", estN: 1},
			},
			want: []effective{
				{person: "actor:desktop", repo: "a", model: "m", billing: "api", cost: "2.000000", basis: "local_estimated", in: 2, actors: "desktop"},
				{person: "actor:laptop", repo: "a", model: "m", billing: "api", cost: "1.000000", basis: "local_estimated", in: 1, actors: "laptop"},
			},
		},
		{
			name:   "two devices of one person merge; sources of one tool merge",
			people: map[string]string{"laptop": "ana", "desktop": "ana"},
			days: []day{
				{actor: "laptop", origin: "local", repo: "a", model: "m", in: 1, out: 1, estimated: "1.00", estN: 1},
				{actor: "desktop", origin: "local", repo: "a", model: "m", in: 2, out: 2, estimated: "2.00", estN: 1},
			},
			want: []effective{
				{person: "ana", repo: "a", model: "m", billing: "api", cost: "3.000000", basis: "local_estimated", in: 3, out: 3, actors: "desktop,laptop"},
			},
		},
		{
			name:   "different days and tools are separate groups",
			people: map[string]string{"laptop": "ana", "ana@acme": "ana"},
			days: []day{
				{actor: "ana@acme", origin: "api", model: "m", reported: "10.00"},
				{actor: "laptop", origin: "local", date: "2026-11-03", repo: "a", model: "m", in: 1, estimated: "1.00", estN: 1},
				{actor: "laptop", origin: "local", tool: "codex", repo: "a", model: "gpt-5.4", in: 1, estimated: "2.00", estN: 1},
			},
			want: []effective{
				{person: "ana", model: "m", billing: "api", cost: "10.000000", basis: "api", actors: "ana@acme"},
				{person: "ana", tool: "codex", repo: "a", model: "gpt-5.4", billing: "api", cost: "2.000000", basis: "local_estimated", in: 1, actors: "laptop"},
				{person: "ana", date: "2026-11-03", repo: "a", model: "m", billing: "api", cost: "1.000000", basis: "local_estimated", in: 1, actors: "laptop"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			org, names := seedEffective(t, ctx, db, tc)
			got := queryEffective(t, ctx, db, org, names)
			want := normalizeWant(tc.want)
			if !slices.Equal(got, want) {
				t.Errorf("rows:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			checkCountedOnce(t, ctx, db, org)
		})
	}
}

// seedEffective writes a case into its own org and returns the org id and a
// map from actor and person ids back to their names.
func seedEffective(t *testing.T, ctx context.Context, db *pgxpool.Pool, tc effectiveCase) (string, map[string]string) {
	t.Helper()
	org := id.New()
	if _, err := db.Exec(ctx, `INSERT INTO orgs (id, name) VALUES ($1, $2)`, org, tc.name); err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	people := map[string]string{}
	actors := map[string]string{}
	for actor, person := range tc.people {
		var pid *string
		if person != "" {
			if _, ok := people[person]; !ok {
				personID := id.New()
				if _, err := db.Exec(ctx, `INSERT INTO people (id, org_id, display_name) VALUES ($1, $2, $3)`, personID, org, person); err != nil {
					t.Fatal(err)
				}
				people[person] = personID
				names[personID] = person
			}
			p := people[person]
			pid = &p
		}
		actorID := id.New()
		if _, err := db.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value, person_id) VALUES ($1, $2, 'unknown', $3, $4)`, actorID, org, actor, pid); err != nil {
			t.Fatal(err)
		}
		actors[actor] = actorID
		names[actorID] = actor
	}
	for i, d := range tc.days {
		actorID, ok := actors[d.actor]
		if !ok {
			t.Fatalf("day %d: unknown actor %q", i, d.actor)
		}
		// alternate the source, so rows of one tool from different sources are merged
		source := fmt.Sprintf("%s_source_%d", d.origin, i%2)
		if _, err := db.Exec(ctx, `INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode,
			input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, event_count,
			cost_reported_usd, cost_estimated_usd, estimated_event_count, unpriced_event_count)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, 1, $14, $15, $16, $17)`,
			org, or(d.date, "2026-11-02"), source, or(d.tool, "claude_code"), d.origin, actorID, d.repo, d.model, or(d.billing, "api"),
			d.in, d.out, d.cr, d.cw, or(d.reported, "0"), or(d.estimated, "0"), d.estN, d.unpricedN); err != nil {
			t.Fatalf("day %d: %v", i, err)
		}
	}
	return org, names
}

func queryEffective(t *testing.T, ctx context.Context, db *pgxpool.Pool, org string, names map[string]string) []string {
	t.Helper()
	rows, err := db.Query(ctx, `SELECT coalesce(person_id::text, ''), person_key, actor_ids::text[], tool, day::text, repo, model, billing_mode,
		round(cost_usd, 6)::text, cost_basis, is_api_equivalent, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens
		FROM cost_daily_effective WHERE org_id = $1`, org)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var (
			e         effective
			personID  string
			personKey string
			actorIDs  []string
		)
		if err := rows.Scan(&personID, &personKey, &actorIDs, &e.tool, &e.date, &e.repo, &e.model, &e.billing,
			&e.cost, &e.basis, &e.apiEquivalent, &e.in, &e.out, &e.cr, &e.cw); err != nil {
			t.Fatal(err)
		}
		if personID != "" {
			if personKey != personID {
				t.Errorf("person_key %s for person %s", personKey, personID)
			}
			e.person = names[personID]
		} else {
			actor, ok := strings.CutPrefix(personKey, "actor:")
			if !ok {
				t.Errorf("unassigned person_key %q", personKey)
			}
			e.person = "actor:" + names[actor]
		}
		var as []string
		for _, id := range actorIDs {
			as = append(as, names[id])
		}
		slices.Sort(as)
		e.actors = strings.Join(as, ",")
		out = append(out, e.String())
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

// checkCountedOnce checks that every group's effective cost is its API total
// when there is one, and its local cost otherwise: never both.
func checkCountedOnce(t *testing.T, ctx context.Context, db *pgxpool.Pool, org string) {
	t.Helper()
	rows, err := db.Query(ctx, `
		WITH g AS (
			SELECT u.day, coalesce(a.person_id::text, 'actor:' || u.actor_id::text) AS person_key, u.tool,
				coalesce(sum(u.cost_reported_usd + u.cost_estimated_usd) FILTER (WHERE u.origin = 'api'), 0) AS api,
				coalesce(sum(u.cost_reported_usd + u.cost_estimated_usd) FILTER (WHERE u.origin = 'local'), 0) AS local
			FROM usage_daily u JOIN actors a ON a.id = u.actor_id
			WHERE u.org_id = $1 GROUP BY 1, 2, 3),
		e AS (
			SELECT day, person_key, tool, sum(cost_usd) AS cost
			FROM cost_daily_effective WHERE org_id = $1 GROUP BY 1, 2, 3)
		SELECT g.day::text, g.person_key, g.tool, round(coalesce(e.cost, 0), 6)::text,
			round(CASE WHEN g.api > 0 THEN g.api ELSE g.local END, 6)::text
		FROM g LEFT JOIN e USING (day, person_key, tool)`, org)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var d, p, tool, got, want string
		if err := rows.Scan(&d, &p, &tool, &got, &want); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s %s %s: effective cost %s, want %s", d, p, tool, got, want)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
}

func normalizeWant(ws []effective) []string {
	out := make([]string, 0, len(ws))
	for _, w := range ws {
		w.tool = or(w.tool, "claude_code")
		w.date = or(w.date, "2026-11-02")
		out = append(out, w.String())
	}
	slices.Sort(out)
	return out
}

func (e effective) String() string {
	return fmt.Sprintf("%s %s %s repo=%q model=%s billing=%s cost=%s basis=%s api_eq=%v tokens=%d/%d/%d/%d actors=%s",
		e.person, e.tool, e.date, e.repo, e.model, e.billing, e.cost, e.basis, e.apiEquivalent, e.in, e.out, e.cr, e.cw, e.actors)
}

func or(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
