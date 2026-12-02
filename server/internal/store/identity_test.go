package store

import (
	"context"
	"errors"
	"testing"

	"github.com/tokenkitty/tokenkitty/internal/id"
	"github.com/tokenkitty/tokenkitty/pricing"
)

func str(s string) *string { return &s }

func identityStore(t *testing.T) (*Store, string) {
	t.Helper()
	db, _ := testDB(t)
	org, _, err := EnsureOrg(context.Background(), db, "Acme", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	return New(db, org.ID, pricing.Default()), org.ID
}

func TestTeamsAndPeople(t *testing.T) {
	s, _ := identityStore(t)
	ctx := context.Background()
	const admin = "" // audit entries without a user are allowed (CLI)

	platform, err := s.CreateTeam(ctx, admin, TeamInput{Name: str(" Platform "), CostCenter: str("CC-1")})
	if err != nil || platform.Name != "Platform" || platform.CostCenter != "CC-1" {
		t.Fatalf("create team: %+v %v", platform, err)
	}
	if _, err := s.CreateTeam(ctx, admin, TeamInput{Name: str("Platform")}); !errors.Is(err, ErrExists) {
		t.Errorf("duplicate team: %v", err)
	}

	ana, err := s.CreatePerson(ctx, admin, PersonInput{DisplayName: str("Ana"), PrimaryEmail: str("ana@example.com"), TeamID: &platform.ID})
	if err != nil || ana.TeamName != "Platform" || !ana.Active || ana.PrimaryEmail != "ana@example.com" {
		t.Fatalf("create person: %+v %v", ana, err)
	}
	cases := []struct {
		name string
		in   PersonInput
		want error
	}{
		{"email taken in another case", PersonInput{DisplayName: str("Ana 2"), PrimaryEmail: str("ANA@example.com")}, ErrExists},
		{"unknown team", PersonInput{DisplayName: str("Bob"), TeamID: str(id.New())}, ErrNoTeam},
		{"no email, no team", PersonInput{DisplayName: str("Bob")}, nil},
	}
	for _, tc := range cases {
		if _, err := s.CreatePerson(ctx, admin, tc.in); !errors.Is(err, tc.want) {
			t.Errorf("%s: %v, want %v", tc.name, err, tc.want)
		}
	}

	// changes: rename, deactivate, clear email and team
	got, err := s.UpdatePerson(ctx, admin, ana.ID, PersonInput{DisplayName: str("Ana B."), Active: new(bool)})
	if err != nil || got.DisplayName != "Ana B." || got.Active || got.TeamID != platform.ID {
		t.Errorf("update: %+v %v", got, err)
	}
	got, err = s.UpdatePerson(ctx, admin, ana.ID, PersonInput{PrimaryEmail: str(""), TeamID: str("")})
	if err != nil || got.PrimaryEmail != "" || got.TeamID != "" {
		t.Errorf("clear: %+v %v", got, err)
	}
	if _, err := s.UpdatePerson(ctx, admin, id.New(), PersonInput{DisplayName: str("x")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("update missing: %v", err)
	}

	// deleting a team keeps its people
	if _, err := s.UpdatePerson(ctx, admin, ana.ID, PersonInput{TeamID: &platform.ID}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteTeam(ctx, admin, platform.ID); err != nil {
		t.Fatal(err)
	}
	people, _ := s.ListPeople(ctx)
	if len(people) != 2 || people[0].DisplayName != "Ana B." || people[0].TeamID != "" {
		t.Errorf("people after team delete: %+v", people)
	}
	if err := s.DeleteTeam(ctx, admin, platform.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("delete missing team: %v", err)
	}

	var audits int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM audit_log`).Scan(&audits); err != nil || audits != 7 {
		t.Errorf("audit entries = %d, %v (want one per successful change)", audits, err)
	}
}

// TestActorMapping is the M3.5 acceptance path: mapping an actor moves its
// history to the person at once, with no rebuild, also for days whose raw
// events are gone; the double-count badge shows until the actor is mapped.
func TestActorMapping(t *testing.T) {
	s, org := identityStore(t)
	ctx := context.Background()
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(ctx, sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	ana, err := s.CreatePerson(ctx, "", PersonInput{DisplayName: str("Ana")})
	if err != nil {
		t.Fatal(err)
	}
	laptop, key, other := id.New(), id.New(), id.New()
	exec(`INSERT INTO actors (id, org_id, kind, value, person_id) VALUES ($1, $4, 'device', 'd1', $5), ($2, $4, 'api_key', 'key-7', NULL), ($3, $4, 'email', 'x@example.com', NULL)`,
		laptop, key, other, org, ana.ID)
	// rollups only: raw events for these days are already gone
	exec(`INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, model, billing_mode, event_count, cost_estimated_usd, cost_reported_usd) VALUES
		($1, '2026-06-01', 'claude_code_local', 'claude_code', 'local', $2, 'm', 'api', 1, 3, 0),
		($1, '2026-06-01', 'anthropic_api', 'claude_code', 'api', $3, 'm', 'api', 1, 0, 10),
		($1, '2026-06-02', 'anthropic_api', 'claude_code', 'api', $4, 'm', 'api', 1, 0, 5)`, org, laptop, key, other)

	badge := func() map[string]bool {
		t.Helper()
		actors, err := s.ListActors(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]bool{}
		for _, a := range actors {
			out[a.Value] = a.PossibleDoubleCount
		}
		return out
	}
	// key-7 has API spend on a day and tool where Ana has local usage; x@ does not overlap
	if got := badge(); len(got) != 2 || !got["key-7"] || got["x@example.com"] {
		t.Errorf("unassigned before mapping: %v", got)
	}
	june := Filter{From: "2026-06-01", To: "2026-06-30", People: []string{ana.ID}}
	if sum, _ := s.Summary(ctx, june); sum.CostRealUSD != "3.000000" {
		t.Errorf("Ana before mapping: %s, want 3 (her local estimate)", sum.CostRealUSD)
	}

	a, err := s.MapActor(ctx, "", key, ana.ID)
	if err != nil || a.PersonID != ana.ID || a.PersonName != "Ana" || a.PossibleDoubleCount {
		t.Fatalf("map: %+v %v", a, err)
	}
	// the API total now replaces Ana's local estimate for that day: counted once
	if sum, _ := s.Summary(ctx, june); sum.CostRealUSD != "10.000000" {
		t.Errorf("Ana after mapping: %s, want 10", sum.CostRealUSD)
	}
	if got := badge(); len(got) != 1 || got["x@example.com"] {
		t.Errorf("unassigned after mapping: %v", got)
	}

	// unmapping puts it back
	if _, err := s.MapActor(ctx, "", key, ""); err != nil {
		t.Fatal(err)
	}
	if sum, _ := s.Summary(ctx, june); sum.CostRealUSD != "3.000000" {
		t.Errorf("Ana after unmapping: %s", sum.CostRealUSD)
	}

	if _, err := s.MapActor(ctx, "", key, id.New()); !errors.Is(err, ErrNoPerson) {
		t.Errorf("map to missing person: %v", err)
	}
	if _, err := s.MapActor(ctx, "", id.New(), ana.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("map missing actor: %v", err)
	}

	// deleting a person leaves their usage in the totals, unassigned
	if err := s.DeletePerson(ctx, "", ana.ID); err != nil {
		t.Fatal(err)
	}
	all, err := s.ListActors(ctx, false)
	if err != nil || len(all) != 3 {
		t.Fatalf("actors: %+v %v", all, err)
	}
	for _, a := range all {
		if a.PersonID != "" {
			t.Errorf("%s still mapped after delete", a.Value)
		}
		if a.Value == "d1" && a.LastUsedOn != "2026-06-01" {
			t.Errorf("last used %q", a.LastUsedOn)
		}
	}
	if sum, _ := s.Summary(ctx, Filter{From: "2026-06-01", To: "2026-06-30"}); sum.CostRealUSD != "18.000000" {
		t.Errorf("org total after delete: %s, want 18 (3 + 10 + 5, nothing lost)", sum.CostRealUSD)
	}
}
