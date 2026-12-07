package store

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

// PullRequest is a merged PR's metadata (M4.2, D60): no title, body or code.
type PullRequest struct {
	Repo        string // github.com/owner/name, lowercase
	Number      int
	AuthorLogin string // GitHub login, lowercase; "" for a deleted account
	AuthorIsBot bool
	MergedAt    time.Time
}

// GitHubActorValue is the github_login actor value for a login (D17).
func GitHubActorValue(login string) string { return "github:" + strings.ToLower(login) }

// SavePullRequests upserts merged PRs and creates a github_login actor for
// each human author that has none. It returns how many PRs were new or changed.
func (s *Store) SavePullRequests(ctx context.Context, prs []PullRequest) (int, error) {
	if len(prs) == 0 {
		return 0, nil
	}
	var (
		repos, logins []string
		numbers       []int32
		bots          []bool
		merged        []time.Time
		actorIDs      []string
		actorValues   []string
	)
	seen := map[string]bool{}
	for _, p := range prs {
		repos = append(repos, strings.ToLower(p.Repo))
		numbers = append(numbers, int32(p.Number)) // #nosec G115 -- PR numbers are far below 2^31
		login := strings.ToLower(p.AuthorLogin)
		logins = append(logins, login)
		bots = append(bots, p.AuthorIsBot)
		merged = append(merged, p.MergedAt.UTC())
		if login != "" && !p.AuthorIsBot && !seen[login] {
			seen[login] = true
			actorIDs = append(actorIDs, id.New())
			actorValues = append(actorValues, GitHubActorValue(login))
		}
	}
	var changed int
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `
			INSERT INTO pull_requests (org_id, repo, number, author_login, author_is_bot, merged_at)
			SELECT $1, r, n, nullif(l, ''), b, m FROM unnest($2::text[], $3::int[], $4::text[], $5::bool[], $6::timestamptz[]) AS x(r, n, l, b, m)
			ON CONFLICT (org_id, repo, number) DO UPDATE SET
				author_login = EXCLUDED.author_login, author_is_bot = EXCLUDED.author_is_bot, merged_at = EXCLUDED.merged_at
			WHERE (pull_requests.author_login, pull_requests.author_is_bot, pull_requests.merged_at)
				IS DISTINCT FROM (EXCLUDED.author_login, EXCLUDED.author_is_bot, EXCLUDED.merged_at)`,
			s.orgID, repos, numbers, logins, bots, merged)
		if err != nil {
			return fmt.Errorf("save pull requests: %w", err)
		}
		changed = int(tag.RowsAffected())
		if len(actorIDs) == 0 {
			return nil
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO actors (id, org_id, kind, value)
			SELECT i::uuid, $1, 'github_login', v FROM unnest($2::text[], $3::text[]) AS x(i, v)
			ON CONFLICT (org_id, kind, value) DO NOTHING`, s.orgID, actorIDs, actorValues)
		if err != nil {
			return fmt.Errorf("save github actors: %w", err)
		}
		return nil
	})
	return changed, err
}

// UnlinkedGitHubLogins returns those of the logins whose github_login actor has no person.
func (s *Store) UnlinkedGitHubLogins(ctx context.Context, logins []string) ([]string, error) {
	values := make([]string, 0, len(logins))
	for _, l := range logins {
		values = append(values, GitHubActorValue(l))
	}
	rows, err := s.db.Query(ctx, `SELECT substr(value, 8) FROM actors
		WHERE org_id = $1 AND kind = 'github_login' AND person_id IS NULL AND value = ANY($2) ORDER BY value`, s.orgID, values)
	if err != nil {
		return nil, fmt.Errorf("unlinked github logins: %w", err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// LinkGitHubLogin links a login's actor to the person whose primary email is
// one of the login's verified emails (D17). It only fills an empty person,
// never overriding an admin's mapping, and only when exactly one person
// matches. It reports whether it linked.
func (s *Store) LinkGitHubLogin(ctx context.Context, login string, verifiedEmails []string) (bool, error) {
	var emails []string
	for _, e := range verifiedEmails {
		if e = strings.ToLower(strings.TrimSpace(e)); e != "" {
			emails = append(emails, e)
		}
	}
	if len(emails) == 0 {
		return false, nil
	}
	slices.Sort(emails)
	tag, err := s.db.Exec(ctx, `
		UPDATE actors a SET person_id = m.id
		FROM (SELECT min(p.id::text)::uuid AS id FROM people p
		      WHERE p.org_id = $1 AND lower(p.primary_email) = ANY($3)
		      HAVING count(*) = 1) m
		WHERE a.org_id = $1 AND a.kind = 'github_login' AND a.value = $2 AND a.person_id IS NULL`,
		s.orgID, GitHubActorValue(login), slices.Compact(emails))
	if err != nil {
		return false, fmt.Errorf("link github login: %w", err)
	}
	return tag.RowsAffected() > 0, nil
}

// RepoEfficiency is a repo's spend and merged PRs in a range. Spend comes from
// the effective cost (D6) attributed by repo.
type RepoEfficiency struct {
	Repo                 string
	MergedPRs            int64
	CostRealUSD          string
	CostAPIEquivalentUSD string
}

// Efficiency returns spend and merged PRs per repo for a filter, largest
// spend first. PRs follow the date, repo, person and team filters (through
// the author's github_login actor); tool, model and billing filters apply to
// spend only, because a PR has none of them.
func (s *Store) Efficiency(ctx context.Context, f Filter) ([]RepoEfficiency, error) {
	rows, err := s.db.Query(ctx, `
		WITH spend AS (
			SELECT e.repo,
			       coalesce(sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent), 0) AS cost_real,
			       coalesce(sum(e.cost_usd) FILTER (WHERE e.is_api_equivalent), 0) AS cost_equiv`+effectiveFrom+` AND e.repo <> ''
			GROUP BY e.repo
		), prs AS (
			SELECT pr.repo, count(*) AS n
			FROM pull_requests pr
			JOIN orgs o ON o.id = pr.org_id
			LEFT JOIN actors a ON a.org_id = pr.org_id AND a.kind = 'github_login' AND a.value = 'github:' || pr.author_login
			LEFT JOIN people p ON p.id = a.person_id
			WHERE pr.org_id = $1
			  AND pr.merged_at >= ($2::date)::timestamp AT TIME ZONE o.reporting_tz
			  AND pr.merged_at < ($3::date + 1)::timestamp AT TIME ZONE o.reporting_tz
			  AND ($5::text[] IS NULL OR p.team_id::text = ANY($5))
			  AND ($6::text[] IS NULL OR coalesce(a.person_id::text, 'actor:' || a.id::text) = ANY($6))
			  AND ($7::text[] IS NULL OR pr.repo = ANY($7))
			GROUP BY pr.repo
		)
		SELECT coalesce(s.repo, p.repo), coalesce(p.n, 0),
		       round(coalesce(s.cost_real, 0), 6)::text, round(coalesce(s.cost_equiv, 0), 6)::text
		FROM spend s FULL JOIN prs p ON p.repo = s.repo
		ORDER BY coalesce(s.cost_real, 0) + coalesce(s.cost_equiv, 0) DESC, coalesce(p.n, 0) DESC, 1`,
		s.filterArgs(f)...)
	if err != nil {
		return nil, fmt.Errorf("efficiency: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (RepoEfficiency, error) {
		var e RepoEfficiency
		err := r.Scan(&e.Repo, &e.MergedPRs, &e.CostRealUSD, &e.CostAPIEquivalentUSD)
		return e, err
	})
}
