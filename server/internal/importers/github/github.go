// Package github syncs merged pull requests for cost per merged PR (M4.2, D60).
//
// Verified against GitHub's docs on 2026-12-07 (REST API version 2026-03-10,
// GraphQL); not yet against a live organization:
//
//	GET  /repos/{owner}/{repo}/pulls?state=closed&sort=updated&direction=desc   merged PRs
//	GET  /orgs/{org}/repos (or /users/{user}/repos)                             "owner/*" repo lists
//	POST /graphql  user(login).organizationVerifiedDomainEmails(login: org)     verified emails
//
// Only PR metadata is stored: repo, number, author login, whether the author
// is a bot, and when it merged. Never titles, bodies or code.
//
// Authors become github_login actors (D17). One links to a person only when
// GitHub returns a verified email equal to the person's primary email. The
// only API that returns another user's verified emails is
// organizationVerifiedDomainEmails, which GitHub shows to owners of Enterprise
// Cloud organizations with verified domains; for everyone else it returns
// nothing, so those authors wait on the Unassigned page for an admin. The
// public profile email is not used: it is not a verification.
package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/server/internal/importers"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

const (
	defaultBaseURL = "https://api.github.com"
	apiVersion     = "2026-03-10"
	maxBody        = 32 << 20
	maxAttempts    = 4
	maxPages       = 50 // per repo and run: 5,000 PRs
	maxRepos       = 500
	loginsPerQuery = 25
)

// Store is what the sync needs from storage.
type Store interface {
	SavePullRequests(ctx context.Context, prs []store.PullRequest) (int, error)
	UnlinkedGitHubLogins(ctx context.Context, logins []string) ([]string, error)
	LinkGitHubLogin(ctx context.Context, login string, verifiedEmails []string) (bool, error)
}

// Importer syncs merged PRs of a list of repositories.
type Importer struct {
	Version string
	Store   Store
	BaseURL string
	Client  *http.Client
	Sleep   func(time.Duration)
}

var (
	_ importers.Importer = (*Importer)(nil)
	_ importers.Syncer   = (*Importer)(nil)
)

func (i *Importer) Name() string  { return "github" }
func (i *Importer) Label() string { return "GitHub pull requests (cost per merged PR)" }

func (i *Importer) Fields() []importers.Field {
	return []importers.Field{
		{Name: "repos", Label: "Repositories", Required: true,
			Help: "Comma-separated, for example acme/api, acme/web. acme/* means every repository of acme."},
		{Name: "token", Label: "Access token", Secret: true, Required: true,
			Help: "A fine-grained token with read access to Pull requests and Metadata on these repositories. Only PR numbers, authors and merge times are read."},
	}
}

// login and repo name rules, so they are safe in GraphQL and URLs
var (
	loginRe = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})$`)
	nameRe  = regexp.MustCompile(`^[A-Za-z0-9._-]{1,100}$`)
)

type spec struct {
	owner, name string // name "*" means every repository of owner
}

func parseRepos(s string) ([]spec, error) {
	var out []spec
	for _, part := range strings.Split(s, ",") {
		part = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(part), "github.com/"))
		if part == "" {
			continue
		}
		owner, name, ok := strings.Cut(part, "/")
		if !ok || !loginRe.MatchString(owner) || (name != "*" && (!nameRe.MatchString(name) || name == "." || name == "..")) {
			return nil, &importers.FieldError{Field: "repos", Problem: fmt.Sprintf("%q is not owner/repo or owner/*", part)}
		}
		out = append(out, spec{owner, name})
	}
	if len(out) == 0 {
		return nil, &importers.FieldError{Field: "repos", Problem: "name at least one repository"}
	}
	return out, nil
}

// Test resolves the repositories and reads one PR of the first.
func (i *Importer) Test(ctx context.Context, c importers.Credentials) error {
	repos, err := i.repos(ctx, c)
	if err != nil {
		return err
	}
	if len(repos) == 0 {
		return errors.New("no repositories found")
	}
	var prs []pull
	return i.get(ctx, c, "/repos/"+repos[0]+"/pulls", url.Values{"state": {"closed"}, "per_page": {"1"}}, &prs)
}

// Fetch is not used: Sync stores PRs, not usage events.
func (i *Importer) Fetch(context.Context, importers.Credentials, time.Time, time.Time) ([]event.ImportedEvent, error) {
	return nil, nil
}

type repoJSON struct {
	FullName string `json:"full_name"`
}

// repos turns the repos field into "owner/name" paths.
func (i *Importer) repos(ctx context.Context, c importers.Credentials) ([]string, error) {
	specs, err := parseRepos(c["repos"])
	if err != nil {
		return nil, err
	}
	var out []string
	for _, s := range specs {
		if s.name != "*" {
			out = append(out, s.owner+"/"+s.name)
			continue
		}
		all, err := i.ownerRepos(ctx, c, s.owner)
		if err != nil {
			return nil, err
		}
		out = append(out, all...)
	}
	// GitHub names are case-insensitive
	for n := range out {
		out[n] = strings.ToLower(out[n])
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > maxRepos {
		return nil, &importers.FieldError{Field: "repos", Problem: fmt.Sprintf("at most %d repositories", maxRepos)}
	}
	return out, nil
}

// ownerRepos lists an organization's repositories, or a user's.
func (i *Importer) ownerRepos(ctx context.Context, c importers.Credentials, owner string) ([]string, error) {
	var out []string
	for _, base := range []string{"/orgs/", "/users/"} {
		out = out[:0]
		var notFound bool
		for page := 1; page <= maxPages; page++ {
			var list []repoJSON
			err := i.get(ctx, c, base+owner+"/repos", url.Values{"per_page": {"100"}, "page": {strconv.Itoa(page)}, "type": {"all"}}, &list)
			var ae *apiError
			if errors.As(err, &ae) && ae.status == http.StatusNotFound {
				notFound = true
				break
			}
			if err != nil {
				return nil, err
			}
			for _, r := range list {
				// the name goes into request paths: only owner/name forms GitHub allows
				if o, n, ok := strings.Cut(r.FullName, "/"); ok && loginRe.MatchString(o) && nameRe.MatchString(n) && n != "." && n != ".." {
					out = append(out, r.FullName)
				}
			}
			if len(list) < 100 {
				break
			}
		}
		if !notFound {
			return out, nil
		}
	}
	return nil, fmt.Errorf("github: no organization or user %q", owner)
}

type pull struct {
	Number    int        `json:"number"`
	UpdatedAt time.Time  `json:"updated_at"`
	MergedAt  *time.Time `json:"merged_at"`
	User      *struct {
		Login string `json:"login"`
		Type  string `json:"type"`
	} `json:"user"`
	Base struct {
		Repo repoJSON `json:"repo"`
	} `json:"base"`
}

// Sync stores the PRs merged in a repository and updated since from, then
// tries to link new authors by verified email.
func (i *Importer) Sync(ctx context.Context, c importers.Credentials, from, _ time.Time) (int, int, error) {
	if i.Store == nil {
		return 0, 0, errors.New("github: no store")
	}
	repos, err := i.repos(ctx, c)
	if err != nil {
		return 0, 0, err
	}
	var prs []store.PullRequest
	for _, r := range repos {
		got, err := i.merged(ctx, c, r, from)
		if err != nil {
			return 0, 0, fmt.Errorf("%s: %w", r, err)
		}
		prs = append(prs, got...)
	}
	changed, err := i.Store.SavePullRequests(ctx, prs)
	if err != nil {
		return len(prs), 0, err
	}
	i.link(ctx, c, prs)
	return len(prs), changed, nil
}

// merged pages through a repository's closed PRs, most recently updated
// first, until they are older than from.
func (i *Importer) merged(ctx context.Context, c importers.Credentials, repo string, from time.Time) ([]store.PullRequest, error) {
	var out []store.PullRequest
	for page := 1; page <= maxPages; page++ {
		var list []pull
		q := url.Values{"state": {"closed"}, "sort": {"updated"}, "direction": {"desc"}, "per_page": {"100"}, "page": {strconv.Itoa(page)}}
		if err := i.get(ctx, c, "/repos/"+repo+"/pulls", q, &list); err != nil {
			return nil, err
		}
		for _, p := range list {
			if p.UpdatedAt.Before(from) {
				return out, nil
			}
			if p.MergedAt == nil {
				continue
			}
			full := p.Base.Repo.FullName // follows renames
			if full == "" {
				full = repo
			}
			pr := store.PullRequest{Repo: strings.ToLower("github.com/" + full), Number: p.Number, MergedAt: p.MergedAt.UTC()}
			if p.User != nil && loginRe.MatchString(strings.TrimSuffix(p.User.Login, "[bot]")) {
				pr.AuthorLogin = strings.ToLower(p.User.Login)
				pr.AuthorIsBot = p.User.Type == "Bot" || strings.HasSuffix(p.User.Login, "[bot]")
			}
			out = append(out, pr)
		}
		if len(list) < 100 {
			return out, nil
		}
	}
	return out, nil
}

// link asks GitHub for the verified emails of authors that have no person yet,
// in each repository owner's organization. It is best effort: an organization
// that is not Enterprise Cloud, or a token without owner rights, gets no
// emails, and nothing is linked.
func (i *Importer) link(ctx context.Context, c importers.Credentials, prs []store.PullRequest) {
	var logins, owners []string
	for _, p := range prs {
		if p.AuthorLogin != "" && !p.AuthorIsBot {
			logins = append(logins, p.AuthorLogin)
		}
		if parts := strings.Split(p.Repo, "/"); len(parts) == 3 {
			owners = append(owners, parts[1])
		}
	}
	slices.Sort(logins)
	slices.Sort(owners)
	unlinked, err := i.Store.UnlinkedGitHubLogins(ctx, slices.Compact(logins))
	if err != nil || len(unlinked) == 0 {
		return
	}
	linked := map[string]bool{}
	for _, org := range slices.Compact(owners) {
		todo := slices.DeleteFunc(slices.Clone(unlinked), func(l string) bool { return linked[l] })
		for start := 0; start < len(todo); start += loginsPerQuery {
			batch := todo[start:min(start+loginsPerQuery, len(todo))]
			for login, list := range i.verifiedEmails(ctx, c, org, batch) {
				if ok, err := i.Store.LinkGitHubLogin(ctx, login, list); err == nil && ok {
					linked[login] = true
				}
			}
		}
	}
}

// verifiedEmails returns, per login, the emails GitHub has verified in org's
// verified domains. Errors (not an Enterprise organization, not an owner)
// mean no emails.
func (i *Importer) verifiedEmails(ctx context.Context, c importers.Credentials, org string, logins []string) map[string][]string {
	if !loginRe.MatchString(org) {
		return nil
	}
	var q strings.Builder
	q.WriteString("query {")
	for n, l := range logins {
		if !loginRe.MatchString(l) {
			continue
		}
		// logins and org are checked against loginRe, so they are safe in the query
		fmt.Fprintf(&q, ` u%d: user(login: %q) { login organizationVerifiedDomainEmails(login: %q) }`, n, l, org)
	}
	q.WriteString(" }")
	var resp struct {
		Data map[string]*struct {
			Login  string   `json:"login"`
			Emails []string `json:"organizationVerifiedDomainEmails"`
		} `json:"data"`
	}
	if err := i.post(ctx, c, "/graphql", map[string]string{"query": q.String()}, &resp); err != nil {
		return nil
	}
	out := map[string][]string{}
	for _, u := range resp.Data {
		if u != nil && len(u.Emails) > 0 {
			out[strings.ToLower(u.Login)] = u.Emails
		}
	}
	return out
}

type apiError struct {
	status  int
	message string
}

func (e *apiError) Error() string {
	switch e.status {
	case http.StatusUnauthorized:
		return "GitHub rejected the token (401): " + e.message
	case http.StatusForbidden, http.StatusNotFound:
		return fmt.Sprintf("the token cannot read this repository or organization (%d): %s", e.status, e.message)
	}
	return fmt.Sprintf("GitHub API error %d: %s", e.status, e.message)
}

func (i *Importer) get(ctx context.Context, c importers.Credentials, path string, q url.Values, out any) error {
	return i.do(ctx, c, http.MethodGet, path+"?"+q.Encode(), nil, out)
}

func (i *Importer) post(ctx context.Context, c importers.Credentials, path string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return i.do(ctx, c, http.MethodPost, path, data, out)
}

func (i *Importer) do(ctx context.Context, c importers.Credentials, method, path string, body []byte, out any) error {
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
	var last error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		// #nosec G704 -- the host is fixed (api.github.com, or a test server); paths only hold owner/repo names checked against loginRe and nameRe
		req, err := http.NewRequestWithContext(ctx, method, base+path, bytes.NewReader(body))
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c["token"])
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("X-GitHub-Api-Version", apiVersion)
		req.Header.Set("User-Agent", "Tokenkitty/"+i.Version+" (https://github.com/tokenkitty/tokenkitty)")
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := client.Do(req) // #nosec G704 -- see the request above
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = fmt.Errorf("github: %w", err)
			if attempt < maxAttempts {
				sleep(backoff(attempt, ""))
			}
			continue
		}
		data, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		_ = resp.Body.Close()
		if err != nil {
			// a connection cut mid-response is as temporary as one that failed to open
			if ctx.Err() != nil {
				return ctx.Err()
			}
			last = fmt.Errorf("github: read response: %w", err)
			if attempt < maxAttempts {
				sleep(backoff(attempt, ""))
			}
			continue
		}
		if resp.StatusCode == http.StatusOK {
			if err := json.Unmarshal(data, out); err != nil {
				return fmt.Errorf("github: unexpected response: %w", err)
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
