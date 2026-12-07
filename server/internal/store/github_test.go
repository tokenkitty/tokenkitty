package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

func TestPullRequests(t *testing.T) {
	s, org := identityStore(t)
	ctx := context.Background()
	at := func(day string) time.Time { tm, _ := time.Parse(time.DateOnly, day); return tm.Add(15 * time.Hour) }
	prs := []PullRequest{
		{Repo: "github.com/Acme/API", Number: 1, AuthorLogin: "Ana-S", MergedAt: at("2026-12-01")},
		{Repo: "github.com/acme/api", Number: 2, AuthorLogin: "dependabot[bot]", AuthorIsBot: true, MergedAt: at("2026-12-02")},
		{Repo: "github.com/acme/api", Number: 3, AuthorLogin: "", MergedAt: at("2026-12-03")}, // deleted account
		{Repo: "github.com/acme/web", Number: 1, AuthorLogin: "bo", MergedAt: at("2026-12-03")},
	}
	if n, err := s.SavePullRequests(ctx, prs); err != nil || n != 4 {
		t.Fatalf("save: %d %v", n, err)
	}
	// saving again changes nothing; a corrected merge time is one change
	if n, _ := s.SavePullRequests(ctx, prs); n != 0 {
		t.Errorf("resave: %d", n)
	}
	prs[0].MergedAt = at("2026-12-04")
	if n, _ := s.SavePullRequests(ctx, prs); n != 1 {
		t.Errorf("changed: %d", n)
	}
	var actors []string
	rows, _ := s.db.Query(ctx, `SELECT value FROM actors WHERE kind = 'github_login' ORDER BY value`)
	for rows.Next() {
		var v string
		_ = rows.Scan(&v)
		actors = append(actors, v)
	}
	if !slices.Equal(actors, []string{"github:ana-s", "github:bo"}) {
		t.Errorf("actors %v (bots and deleted accounts get none)", actors)
	}

	// linking by verified email
	ana, _ := s.CreatePerson(ctx, "", PersonInput{DisplayName: str("Ana"), PrimaryEmail: str("ana@acme.com")})
	bob, _ := s.CreatePerson(ctx, "", PersonInput{DisplayName: str("Bob"), PrimaryEmail: str("bob@acme.com")})
	if got, _ := s.UnlinkedGitHubLogins(ctx, []string{"Ana-S", "bo", "nobody"}); !slices.Equal(got, []string{"ana-s", "bo"}) {
		t.Errorf("unlinked %v", got)
	}
	if ok, err := s.LinkGitHubLogin(ctx, "ana-s", []string{"other@acme.com"}); ok || err != nil {
		t.Errorf("no match: %v %v", ok, err)
	}
	if ok, err := s.LinkGitHubLogin(ctx, "ANA-S", []string{" ANA@acme.com "}); !ok || err != nil {
		t.Errorf("match: %v %v", ok, err)
	}
	if ok, _ := s.LinkGitHubLogin(ctx, "ana-s", []string{"bob@acme.com"}); ok {
		t.Error("relinked an already linked login")
	}
	// an admin's mapping is never overridden
	if _, err := s.db.Exec(ctx, `UPDATE actors SET person_id = $1 WHERE value = 'github:bo'`, bob.ID); err != nil {
		t.Fatal(err)
	}
	if ok, _ := s.LinkGitHubLogin(ctx, "bo", []string{"ana@acme.com"}); ok {
		t.Error("overrode an admin mapping")
	}
	if got, _ := s.UnlinkedGitHubLogins(ctx, []string{"ana-s", "bo"}); len(got) != 0 {
		t.Errorf("still unlinked %v", got)
	}
	_ = ana
	_ = org
}

func TestEfficiency(t *testing.T) {
	s, org := identityStore(t)
	ctx := context.Background()
	ana, _ := s.CreatePerson(ctx, "", PersonInput{DisplayName: str("Ana"), PrimaryEmail: str("ana@acme.com")})
	device := id.New()
	if _, err := s.db.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value, person_id) VALUES ($1, $2, 'device', 'd', $3)`, device, org, ana.ID); err != nil {
		t.Fatal(err)
	}
	spend := func(day, repo, billing, cost string) {
		t.Helper()
		if _, err := s.db.Exec(ctx, `INSERT INTO usage_daily (org_id, day, source, tool, origin, actor_id, repo, model, billing_mode, event_count, cost_estimated_usd, estimated_event_count)
			VALUES ($1, $2, 'claude_code_local', 'claude_code', 'local', $3, $4, 'm', $5, 1, $6, 1)`, org, day, device, repo, billing, cost); err != nil {
			t.Fatal(err)
		}
	}
	spend("2026-12-02", "github.com/acme/api", "api", "30")
	spend("2026-12-03", "github.com/acme/api", "subscription", "90") // API-equivalent
	spend("2026-12-03", "github.com/acme/web", "api", "10")
	spend("2026-12-03", "", "api", "5")                       // no repo: not attributed
	spend("2026-11-20", "github.com/acme/api", "api", "1000") // before the range

	at := func(s string) time.Time { tm, _ := time.Parse(time.RFC3339, s); return tm }
	_, err := s.SavePullRequests(ctx, []PullRequest{
		{Repo: "github.com/acme/api", Number: 1, AuthorLogin: "ana-s", MergedAt: at("2026-12-01T10:00:00Z")},
		{Repo: "github.com/acme/api", Number: 2, AuthorLogin: "ana-s", MergedAt: at("2026-12-02T10:00:00Z")},
		{Repo: "github.com/acme/api", Number: 3, AuthorLogin: "bo", MergedAt: at("2026-12-03T10:00:00Z")},
		{Repo: "github.com/acme/api", Number: 4, AuthorLogin: "bo", MergedAt: at("2026-12-04T00:30:00Z")}, // the day after the range
		{Repo: "github.com/acme/infra", Number: 9, AuthorLogin: "bo", MergedAt: at("2026-12-02T10:00:00Z")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.LinkGitHubLogin(ctx, "ana-s", []string{"ana@acme.com"}); err != nil {
		t.Fatal(err)
	}

	got, err := s.Efficiency(ctx, Filter{From: "2026-12-01", To: "2026-12-03"})
	if err != nil {
		t.Fatal(err)
	}
	want := []RepoEfficiency{
		{Repo: "github.com/acme/api", MergedPRs: 3, CostRealUSD: "30.000000", CostAPIEquivalentUSD: "90.000000"},
		{Repo: "github.com/acme/web", MergedPRs: 0, CostRealUSD: "10.000000", CostAPIEquivalentUSD: "0.000000"},
		{Repo: "github.com/acme/infra", MergedPRs: 1, CostRealUSD: "0.000000", CostAPIEquivalentUSD: "0.000000"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("all:\n got %+v\nwant %+v", got, want)
	}

	// one person: their spend, and the PRs their linked login authored
	mine, _ := s.Efficiency(ctx, Filter{From: "2026-12-01", To: "2026-12-03", People: []string{ana.ID}, Repos: []string{"github.com/acme/api"}})
	if len(mine) != 1 || mine[0].MergedPRs != 2 || mine[0].CostRealUSD != "30.000000" {
		t.Errorf("person: %+v", mine)
	}

	// the reporting time zone moves the day boundary: 00:30 UTC on Dec 4 is Dec 3 in New York
	if _, err := s.db.Exec(ctx, `UPDATE orgs SET reporting_tz = 'America/New_York'`); err != nil {
		t.Fatal(err)
	}
	ny, _ := s.Efficiency(ctx, Filter{From: "2026-12-01", To: "2026-12-03", Repos: []string{"github.com/acme/api"}})
	if len(ny) != 1 || ny[0].MergedPRs != 4 {
		t.Errorf("new york: %+v", ny)
	}
}
