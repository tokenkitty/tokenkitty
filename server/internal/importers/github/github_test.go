package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pricing"
	"github.com/tokenkitty/tokenkitty/server/internal/importers"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

const (
	fixtures  = "../../../../fixtures/github"
	testToken = "github_pat_test_secret"
)

type fakeAPI struct {
	mu        sync.Mutex
	requests  []string
	queries   []string
	graphql   string // fixture for POST /graphql; "" answers with GraphQL errors
	rateLimit int    // answer this many requests with 403 rate limited first
	cut       int    // cut this many responses off halfway first
}

func (f *fakeAPI) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.requests = append(f.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
	limited := f.rateLimit > 0
	if limited {
		f.rateLimit--
	}
	cut := !limited && f.cut > 0
	if cut {
		f.cut--
	}
	f.mu.Unlock()
	if cut {
		// promise a long body, send a little, and drop the connection
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err == nil {
			_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 5000\r\n\r\n[{\"number\": 1")
			_ = buf.Flush()
			_ = conn.Close()
		}
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+testToken || r.Header.Get("X-GitHub-Api-Version") != apiVersion {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"message":"Bad credentials"}`)
		return
	}
	if limited {
		w.Header().Set("x-ratelimit-remaining", "0")
		w.Header().Set("retry-after", "2")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"API rate limit exceeded"}`)
		return
	}
	q := r.URL.Query()
	var file string
	switch {
	case r.Method == http.MethodPost && r.URL.Path == "/graphql":
		var body struct{ Query string }
		data, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(data, &body)
		f.mu.Lock()
		f.queries = append(f.queries, body.Query)
		f.mu.Unlock()
		if f.graphql == "" {
			fmt.Fprint(w, `{"data":{"u0":null,"u1":null},"errors":[{"type":"FORBIDDEN","message":"Must be an organization owner"}]}`)
			return
		}
		file = f.graphql
	case r.URL.Path == "/orgs/acme/repos":
		file = "repos_acme.json"
	case r.URL.Path == "/orgs/octo/repos":
		http.NotFound(w, r)
		return
	case r.URL.Path == "/users/octo/repos":
		fmt.Fprint(w, `[{"full_name":"octo/tool"}]`)
		return
	case r.URL.Path == "/repos/acme/api/pulls" && q.Get("state") == "closed" && q.Get("sort") == "updated" && q.Get("direction") == "desc":
		file = "pulls_api.json"
	case r.URL.Path == "/repos/acme/web/pulls" || r.URL.Path == "/repos/acme/Web/pulls":
		file = "pulls_web.json"
	case r.URL.Path == "/repos/acme/api/pulls" && q.Get("per_page") == "1":
		file = "pulls_api.json"
	}
	if file == "" {
		http.NotFound(w, r)
		return
	}
	data, err := os.ReadFile(filepath.Join(fixtures, file))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = w.Write(data)
}

// memStore records what the sync saves.
type memStore struct {
	prs    map[string]store.PullRequest
	linked map[string][]string
}

func newMemStore() *memStore {
	return &memStore{prs: map[string]store.PullRequest{}, linked: map[string][]string{}}
}

func (m *memStore) SavePullRequests(_ context.Context, prs []store.PullRequest) (int, error) {
	n := 0
	for _, p := range prs {
		k := fmt.Sprintf("%s#%d", p.Repo, p.Number)
		if m.prs[k] != p {
			n++
		}
		m.prs[k] = p
	}
	return n, nil
}
func (m *memStore) UnlinkedGitHubLogins(_ context.Context, logins []string) ([]string, error) {
	var out []string
	for _, l := range logins {
		if _, ok := m.linked[l]; !ok {
			out = append(out, l)
		}
	}
	return out, nil
}
func (m *memStore) LinkGitHubLogin(_ context.Context, login string, emails []string) (bool, error) {
	if !slices.Contains(emails, "ana@acme.com") {
		return false, nil
	}
	m.linked[login] = emails
	return true, nil
}

func newImporter(t *testing.T, f *fakeAPI, s Store) (*Importer, *[]time.Duration) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	var slept []time.Duration
	return &Importer{Version: "0.0.0-test", Store: s, BaseURL: srv.URL, Client: srv.Client(), Sleep: func(d time.Duration) { slept = append(slept, d) }}, &slept
}

var (
	creds = importers.Credentials{"repos": "acme/*", "token": testToken}
	from  = time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC)
)

func TestSync(t *testing.T) {
	f := &fakeAPI{graphql: "graphql_emails.json", rateLimit: 1}
	m := newMemStore()
	imp, slept := newImporter(t, f, m)
	fetched, changed, err := imp.Sync(context.Background(), creds, from, from.Add(30*24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	// api: #12 and #10 merged (#11 closed unmerged; #9 updated before the window stops paging); web: #3, #2
	if fetched != 4 || changed != 4 {
		t.Errorf("fetched %d, changed %d", fetched, changed)
	}
	want := map[string]store.PullRequest{
		"github.com/acme/api#12": {Repo: "github.com/acme/api", Number: 12, AuthorLogin: "ana-s", MergedAt: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)},
		"github.com/acme/api#10": {Repo: "github.com/acme/api", Number: 10, AuthorLogin: "dependabot[bot]", AuthorIsBot: true, MergedAt: time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)},
		"github.com/acme/web#3":  {Repo: "github.com/acme/web", Number: 3, AuthorLogin: "bo", MergedAt: time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)},
		"github.com/acme/web#2":  {Repo: "github.com/acme/web", Number: 2, MergedAt: time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)},
	}
	for k, w := range want {
		if m.prs[k] != w {
			t.Errorf("%s: %+v, want %+v", k, m.prs[k], w)
		}
	}
	if len(m.prs) != len(want) {
		t.Errorf("prs %v", m.prs)
	}
	// privacy: nothing from titles or bodies reaches the store
	for _, p := range m.prs {
		if strings.Contains(fmt.Sprintf("%+v", p), "CANARY") {
			t.Errorf("content stored: %+v", p)
		}
	}
	// the rate limit was waited out
	if len(*slept) != 1 || (*slept)[0] != 2*time.Second {
		t.Errorf("slept %v", *slept)
	}
	// verified emails: one query for the human authors in acme; ana-s links
	if len(f.queries) != 1 || !strings.Contains(f.queries[0], `user(login: "ana-s") { login organizationVerifiedDomainEmails(login: "acme") }`) ||
		!strings.Contains(f.queries[0], `user(login: "bo")`) || strings.Contains(f.queries[0], "dependabot") {
		t.Errorf("queries %q", f.queries)
	}
	if !slices.Equal(m.linked["ana-s"], []string{"ana@acme.com"}) || m.linked["bo"] != nil {
		t.Errorf("linked %v", m.linked)
	}

	// a second run: nothing changes, and linked logins are not asked about again
	_, changed, _ = imp.Sync(context.Background(), creds, from, from.Add(30*24*time.Hour))
	if changed != 0 || len(f.queries) != 2 || strings.Contains(f.queries[1], "ana-s") {
		t.Errorf("rerun: changed %d, queries %q", changed, f.queries)
	}
}

func TestSyncRetriesCutResponses(t *testing.T) {
	m := newMemStore()
	imp, slept := newImporter(t, &fakeAPI{cut: 2}, m)
	if _, _, err := imp.Sync(context.Background(), creds, from, from.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(m.prs) != 4 || len(*slept) != 2 {
		t.Errorf("prs %d, slept %v", len(m.prs), *slept)
	}
}

func TestSyncWithoutEnterprise(t *testing.T) {
	// GraphQL refuses verified emails outside Enterprise Cloud: no links, no failure
	m := newMemStore()
	imp, _ := newImporter(t, &fakeAPI{}, m)
	if _, _, err := imp.Sync(context.Background(), creds, from, from.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if len(m.linked) != 0 || len(m.prs) != 4 {
		t.Errorf("linked %v, prs %d", m.linked, len(m.prs))
	}
}

func TestRepos(t *testing.T) {
	imp, _ := newImporter(t, &fakeAPI{}, newMemStore())
	ctx := context.Background()
	got, err := imp.repos(ctx, importers.Credentials{"repos": " acme/api, github.com/octo/*, acme/API ", "token": testToken})
	if err != nil || !slices.Equal(got, []string{"acme/api", "octo/tool"}) {
		t.Errorf("repos %v %v", got, err)
	}
	for _, bad := range []string{"", "acme", "acme/a b", "-acme/api", "acme/..", "acme/api/x"} {
		_, err := imp.repos(ctx, importers.Credentials{"repos": bad, "token": testToken})
		var fe *importers.FieldError
		if !errors.As(err, &fe) || fe.Field != "repos" {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if err := imp.Test(ctx, creds); err != nil {
		t.Errorf("test: %v", err)
	}
	err = imp.Test(ctx, importers.Credentials{"repos": "acme/api", "token": "wrong"})
	if err == nil || !strings.Contains(err.Error(), "401") || strings.Contains(err.Error(), "wrong") {
		t.Errorf("bad token: %v", err)
	}
}

// TestSyncStore is the M4.2 acceptance against Postgres: PRs sync
// idempotently, a login with a matching verified email links to its person,
// and the others stay unassigned.
func TestSyncStore(t *testing.T) {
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
	org, _, _ := store.EnsureOrg(ctx, db, "Acme", "UTC")
	st := store.New(db, org.ID, pricing.Default())
	name, email := "Ana", "ana@acme.com"
	ana, err := st.CreatePerson(ctx, "", store.PersonInput{DisplayName: &name, PrimaryEmail: &email})
	if err != nil {
		t.Fatal(err)
	}

	imp, _ := newImporter(t, &fakeAPI{graphql: "graphql_emails.json"}, st)
	for run := 1; run <= 2; run++ {
		_, changed, err := imp.Sync(ctx, creds, from, from.Add(30*24*time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		if want := map[int]int{1: 4, 2: 0}[run]; changed != want {
			t.Errorf("run %d: changed %d, want %d", run, changed, want)
		}
	}
	var prs int
	_ = db.QueryRow(ctx, `SELECT count(*) FROM pull_requests`).Scan(&prs)
	if prs != 4 {
		t.Errorf("stored %d PRs", prs)
	}
	type actor struct{ value, person string }
	var got []actor
	rows, _ := db.Query(ctx, `SELECT value, coalesce(person_id::text, '') FROM actors WHERE kind = 'github_login' ORDER BY value`)
	for rows.Next() {
		var a actor
		_ = rows.Scan(&a.value, &a.person)
		got = append(got, a)
	}
	if !slices.Equal(got, []actor{{"github:ana-s", ana.ID}, {"github:bo", ""}}) {
		t.Errorf("actors %+v", got)
	}
}
