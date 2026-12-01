package antigravity

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/repo"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

var update = flag.Bool("update", false, "rewrite golden files")

const (
	fixtureRoot = "../../../fixtures/antigravity"
	convA       = "0a6e0000-0000-4000-8000-00000000a001"
	convB       = "0a6e0000-0000-4000-8000-00000000b002"
	csrf        = "11111111-2222-4333-8444-555555555555"
)

// app is a fake Antigravity install: conversation files, the summary
// database, daemon files and a language server that serves the fixtures.
type app struct {
	home  string
	calls atomic.Int64 // usage RPCs served
}

func newApp(t *testing.T) *app {
	t.Helper()
	a := &app{home: t.TempDir()}
	data := filepath.Join(a.home, ".gemini", "antigravity")
	for _, id := range []string{convA, convB} {
		writeFile(t, filepath.Join(data, "conversations", id+".pb"), []byte("CANARY_ENCRYPTED_CONVERSATION "+id))
	}

	db, err := sql.Open("sqlite", filepath.Join(data, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range []string{
		`CREATE TABLE conversation_summaries (conversation_id text PRIMARY KEY, title text, preview text, workspace_uris text NOT NULL)`,
		`INSERT INTO conversation_summaries VALUES ('` + convA + `', 'CANARY_TITLE', 'CANARY_PREVIEW', '["file:///d:/dev/CANARY_PATH_api"]')`,
		`INSERT INTO conversation_summaries VALUES ('` + convB + `', 'CANARY_TITLE_B', 'CANARY_PREVIEW_B', '["file:///home/dev/CANARY_PATH_scratch"]')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, ok := strings.CutPrefix(r.URL.Path, "/"+service+"/")
		if !ok || r.Method != http.MethodPost || r.Header.Get("X-Codeium-Csrf-Token") != csrf {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		switch method {
		case "Heartbeat":
			_, _ = w.Write([]byte(`{}`))
		case "GetCascadeTrajectoryGeneratorMetadata":
			a.calls.Add(1)
			var req struct {
				CascadeID string `json:"cascadeId"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			b, err := os.ReadFile(filepath.Join(fixtureRoot, "rpc", filepath.Base(req.CascadeID)+".json"))
			if err != nil {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			_, _ = w.Write(b)
		default:
			http.Error(w, "unimplemented", http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	port := srv.Listener.Addr().(*net.TCPAddr).Port

	// a daemon file left by an exited server, newer than the live one
	daemon := filepath.Join(data, "daemon")
	writeFile(t, filepath.Join(daemon, fmt.Sprintf("hub_%d.json", port)),
		fmt.Appendf(nil, `{"pid":1,"httpsPort":1,"httpPort":%d,"csrfToken":%q}`, port, csrf))
	stale := filepath.Join(daemon, "hub_1.json")
	writeFile(t, stale, fmt.Appendf(nil, `{"pid":2,"httpPort":%d,"csrfToken":%q}`, closedPort(t), csrf))
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(stale, future, future); err != nil {
		t.Fatal(err)
	}
	return a
}

func closedPort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	_ = l.Close()
	return port
}

func writeFile(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func testSource() *Source {
	return &Source{
		CollectorVersion: "0.0.0-test",
		Repo: func(dir string) string {
			switch {
			case strings.HasSuffix(dir, "CANARY_PATH_api"):
				return "github.com/acme/api"
			case strings.HasSuffix(dir, "CANARY_PATH_scratch"):
				return repo.LocalID("scratch") // a fixed id: the path differs per OS
			}
			return ""
		},
	}
}

func (a *app) env() sources.Env {
	return sources.Env{Home: a.home, Getenv: func(string) string { return "" }}
}

func readAll(t *testing.T, s *Source, e sources.Env) []event.UsageEvent {
	t.Helper()
	files, err := s.Detect(e)
	if err != nil {
		t.Fatal(err)
	}
	var all []event.UsageEvent
	for _, f := range files {
		evs, _, err := s.Read(context.Background(), f, sources.Cursor{})
		if err != nil {
			t.Fatalf("Read(%s): %v", f, err)
		}
		all = append(all, evs...)
	}
	all = s.Dedupe(all)
	slices.SortFunc(all, func(a, b event.UsageEvent) int {
		if c := a.OccurredAt.Compare(b.OccurredAt); c != 0 {
			return c
		}
		return strings.Compare(a.EventID, b.EventID)
	})
	return all
}

func TestGolden(t *testing.T) {
	got, err := json.MarshalIndent(readAll(t, testSource(), newApp(t).env()), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	golden := filepath.Join(fixtureRoot, "golden.json")
	if *update {
		if err := os.WriteFile(golden, got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("read golden (run task fixtures to create it): %v", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("events differ from %s; run `task fixtures` if the change is intended\n got:\n%s", golden, got)
	}
}

func TestExpectedEvents(t *testing.T) {
	events := readAll(t, testSource(), newApp(t).env())
	ts := func(s string) time.Time { v, _ := time.Parse(time.RFC3339Nano, s); return v }
	api, scratch := "github.com/acme/api", repo.LocalID("scratch")
	tests := []struct {
		session, turn string
		at            time.Time
		model         string
		provider      event.Provider
		tok           event.Tokens
		repo          string
	}{
		// Claude through Vertex; the placeholder enum is ignored when responseModel is set
		{convB, "resp_fixture_b1", ts("2026-11-29T19:10:00Z"), "claude-opus-4-6-thinking", event.ProviderAnthropic,
			event.Tokens{Input: 8000, CacheRead: 30000, CacheWrite: 1200, Output: 400}, scratch},
		// no responseModel: the enum is mapped to the model it always stands for
		{convB, "resp_fixture_b2", ts("2026-11-29T19:11:00Z"), "claude-opus-4-6-thinking", event.ProviderAnthropic,
			event.Tokens{Input: 2000, CacheRead: 38000, Output: 100}, scratch},
		// an unknown enum still counts, under its own name
		{convB, "resp_fixture_b3", ts("2026-11-29T19:12:00Z"), "model_placeholder_m999", event.ProviderOther,
			event.Tokens{Input: 50, Output: 5}, scratch},
		{convA, "resp_fixture_a1", ts("2026-11-30T09:00:00.123456Z"), "gemini-3.1-pro-high", event.ProviderGoogle,
			event.Tokens{Input: 14264, Output: 275, Reasoning: 150}, api},
		// two retries returned usage: each is a billed call; the summed top-level usage is not added
		{convA, "resp_fixture_a2_retry1", ts("2026-11-30T09:01:00Z"), "gemini-3.1-pro-high", event.ProviderGoogle,
			event.Tokens{Input: 3300, CacheRead: 12000, Output: 200, Reasoning: 80}, api},
		{convA, "resp_fixture_a2_retry2", ts("2026-11-30T09:01:00Z"), "gemini-3.1-pro-high", event.ProviderGoogle,
			event.Tokens{Input: 3300, CacheRead: 12000, Output: 300, Reasoning: 120}, api},
		// usage only at the top level, identified by responseId, then messageId, then position
		{convA, "resp_fixture_a3", ts("2026-11-30T09:02:00Z"), "gemini-3-flash", event.ProviderGoogle,
			event.Tokens{Input: 3082, CacheRead: 12215, Output: 266, Reasoning: 31}, api},
		{convA, "message:msg_fixture_a4", ts("2026-11-30T09:03:00Z"), "gemini-3-flash", event.ProviderGoogle,
			event.Tokens{Input: 1000, Output: 10}, api},
		{convA, "step:9", ts("2026-11-30T09:04:00Z"), "gemini-3-flash", event.ProviderGoogle,
			event.Tokens{Input: 900, Output: 9}, api},
	}
	if len(events) != len(tests) {
		t.Fatalf("got %d events, want %d", len(events), len(tests))
	}
	slices.SortStableFunc(tests, func(a, b struct {
		session, turn string
		at            time.Time
		model         string
		provider      event.Provider
		tok           event.Tokens
		repo          string
	}) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		return strings.Compare(event.LocalID(event.SourceAntigravityLocal, a.session, a.turn), event.LocalID(event.SourceAntigravityLocal, b.session, b.turn))
	})
	for i, tt := range tests {
		t.Run(tt.turn, func(t *testing.T) {
			e := events[i]
			if e.EventID != event.LocalID(event.SourceAntigravityLocal, tt.session, tt.turn) {
				t.Errorf("event_id does not match %s/%s", tt.session, tt.turn)
			}
			if !e.OccurredAt.Equal(tt.at) || e.Model != tt.model || e.Provider != tt.provider || e.Tokens != tt.tok ||
				e.Repo != tt.repo || e.SessionID != tt.session || e.Tool != event.ToolAntigravity ||
				e.BillingMode != event.BillingSubscription || e.Requests != 1 {
				t.Errorf("got %+v", e)
			}
			if err := e.Validate(); err != nil {
				t.Errorf("invalid: %v", err)
			}
		})
	}
}

// TestPrivacyCanary fails if any content planted in the fixtures reaches an event.
func TestPrivacyCanary(t *testing.T) {
	a := newApp(t)
	var raw []byte
	for _, id := range []string{convA, convB} {
		b, err := os.ReadFile(filepath.Join(fixtureRoot, "rpc", id+".json"))
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, b...)
	}
	raw = append(raw, "CANARY_TITLE CANARY_PREVIEW CANARY_PATH_api CANARY_PATH_scratch CANARY_ENCRYPTED_CONVERSATION"...)
	planted := slices.Compact(slices.Sorted(slices.Values(regexp.MustCompile(`CANARY_[A-Za-z_]+`).FindAllString(string(raw), -1))))
	if len(planted) < 20 {
		t.Fatalf("fixtures plant only %d canaries", len(planted))
	}
	// resolve repos with the real resolver: paths must not leak through it either
	s := testSource()
	s.Repo = nil
	out, err := json.Marshal(readAll(t, s, a.env()))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range planted {
		if bytes.Contains(out, []byte(c)) {
			t.Errorf("content leaked into events: %s", c)
		}
	}
}

func TestCursor(t *testing.T) {
	a := newApp(t)
	s := testSource()
	ctx := context.Background()
	path := filepath.Join(a.home, ".gemini", "antigravity", "conversations", convA+".pb")

	first, cur, err := s.Read(ctx, path, sources.Cursor{})
	if err != nil || len(first) != 6 {
		t.Fatalf("first read: %d events, %v", len(first), err)
	}
	info, _ := os.Stat(path)
	if cur.Offset != info.Size() {
		t.Errorf("cursor = %d, want the file size %d", cur.Offset, info.Size())
	}
	served := a.calls.Load()
	if again, cur2, _ := s.Read(ctx, path, cur); len(again) != 0 || cur2 != cur || a.calls.Load() != served {
		t.Errorf("an unchanged conversation was fetched again")
	}

	// the conversation grows: it is fetched again, with the same event ids
	writeFile(t, path, []byte("CANARY_ENCRYPTED_CONVERSATION longer now"))
	second, _, err := s.Read(ctx, path, cur)
	if err != nil || !slices.EqualFunc(first, second, func(a, b event.UsageEvent) bool { return a.EventID == b.EventID }) {
		t.Errorf("changed conversation: %d events, %v", len(second), err)
	}
}

func TestNotRunning(t *testing.T) {
	tests := []struct {
		name   string
		daemon string // content of the only daemon file; "" for none
	}{
		{"no daemon file", ""},
		{"server exited", `{"httpPort":%d,"csrfToken":"` + csrf + `"}`},
		{"wrong csrf token", `{"httpPort":%d,"csrfToken":"wrong"}`},
		{"garbage", `not json`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := newApp(t)
			daemon := filepath.Join(a.home, ".gemini", "antigravity", "daemon")
			if err := os.RemoveAll(daemon); err != nil {
				t.Fatal(err)
			}
			port := closedPort(t)
			if tt.name == "wrong csrf token" {
				port = liveServerPort(t)
			}
			if tt.daemon != "" {
				d := tt.daemon
				if strings.Contains(d, "%d") {
					d = fmt.Sprintf(d, port)
				}
				writeFile(t, filepath.Join(daemon, "hub_x.json"), []byte(d))
			}
			path := filepath.Join(a.home, ".gemini", "antigravity", "conversations", convA+".pb")
			evs, cur, err := testSource().Read(context.Background(), path, sources.Cursor{Offset: 7})
			if err != nil || len(evs) != 0 || cur.Offset != 7 {
				t.Errorf("got %d events, cursor %d, err %v; want none, the old cursor, no error", len(evs), cur.Offset, err)
			}
		})
	}
}

// liveServerPort is a server that rejects every CSRF token.
func liveServerPort(t *testing.T) int {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "forbidden", http.StatusForbidden)
	}))
	t.Cleanup(srv.Close)
	return srv.Listener.Addr().(*net.TCPAddr).Port
}

func TestDetect(t *testing.T) {
	home := t.TempDir()
	g := filepath.Join(home, ".gemini")
	a := filepath.Join(g, "antigravity", "conversations", convA+".pb")
	b := filepath.Join(g, "antigravity", "conversations", convB+".pb")
	ideCopy := filepath.Join(g, "antigravity-ide", "conversations", convA+".pb") // same conversation
	ideOnly := filepath.Join(g, "antigravity-ide", "conversations", "ide-only.pb")
	for _, p := range []string{a, b, ideCopy, ideOnly, filepath.Join(g, "antigravity", "conversations", "notes.txt"),
		filepath.Join(g, "antigravity", "implicit", "other.pb")} {
		writeFile(t, p, []byte("x"))
	}
	got, err := (&Source{}).Detect(sources.Env{Home: home})
	if err != nil {
		t.Fatal(err)
	}
	if want := slices.Sorted(slices.Values([]string{a, b, ideOnly})); !slices.Equal(got, want) {
		t.Errorf("Detect = %v, want %v", got, want)
	}
	if got, err := (&Source{}).Detect(sources.Env{Home: t.TempDir()}); err != nil || len(got) != 0 {
		t.Errorf("no install: %v, %v", got, err)
	}
}

func TestPathFromURI(t *testing.T) {
	tests := []struct{ uri, want string }{
		{"file:///d:/dev/api", filepath.FromSlash("d:/dev/api")},
		{"file:///D:/My%20Projects/api", filepath.FromSlash("D:/My Projects/api")},
		{"file:///home/dev/api", filepath.FromSlash("/home/dev/api")},
		{"vscode-remote://wsl+ubuntu/home/dev/api", ""},
		{"file://", ""},
		{"::not a uri", ""},
	}
	for _, tt := range tests {
		if got := pathFromURI(tt.uri); got != tt.want {
			t.Errorf("pathFromURI(%q) = %q, want %q", tt.uri, got, tt.want)
		}
	}
}

func TestCount64(t *testing.T) {
	tests := []struct {
		in      string
		want    count64
		wantErr bool
	}{
		{`"123"`, 123, false},
		{`456`, 456, false},
		{`"-5"`, 0, false},
		{`null`, 0, false},
		{`"12x"`, 0, true},
	}
	for _, tt := range tests {
		var c count64
		err := json.Unmarshal([]byte(tt.in), &c)
		if (err != nil) != tt.wantErr || c != tt.want {
			t.Errorf("%s: got %d, %v", tt.in, c, err)
		}
	}
}
