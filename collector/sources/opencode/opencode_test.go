package opencode

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"flag"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/repo"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

var update = flag.Bool("update", false, "rewrite golden files")

const fixtureRoot = "../../../fixtures/opencode"

// install builds an OpenCode data folder from the fixtures: the database from
// opencode.sql and a copy of the older JSON storage.
func install(t *testing.T) (home, dbPath string) {
	t.Helper()
	home = t.TempDir()
	data := filepath.Join(home, ".local", "share", "opencode")
	dbPath = filepath.Join(data, "opencode.db")
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	schema, err := os.ReadFile(filepath.Join(fixtureRoot, "opencode.sql"))
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", dbPath+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(string(schema)); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(fixtureRoot, "storage")
	err = filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		dst := filepath.Join(data, "storage", rel)
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
	return home, dbPath
}

func env(home string, vars map[string]string) sources.Env {
	return sources.Env{Home: home, Getenv: func(k string) string { return vars[k] }}
}

func testSource() *Source {
	return &Source{
		CollectorVersion: "0.0.0-test",
		Repo: func(dir string) string {
			switch {
			case strings.HasSuffix(dir, "CANARY_PATH_api"):
				return "github.com/acme/api"
			case dir == "":
				return ""
			}
			return repo.LocalID(filepath.Base(dir)) // a fixed id: full paths differ per OS
		},
	}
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
	home, _ := install(t)
	got, err := json.MarshalIndent(readAll(t, testSource(), env(home, nil)), "", "  ")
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
	home, _ := install(t)
	events := readAll(t, testSource(), env(home, nil))
	api, old, legacy := "github.com/acme/api", repo.LocalID("CANARY_PATH_old"), repo.LocalID("CANARY_PATH_legacy")
	type want struct {
		session, msg string
		ms           int64
		model        string
		provider     event.Provider
		tok          event.Tokens
		repo, ver    string
	}
	tests := []want{
		// only in the older JSON storage
		{"ses_fixture_legacy", "msg_fixture_legacy1", 1755000000000, "minimax-m2.5-free", event.ProviderOther,
			event.Tokens{Input: 600, CacheRead: 2000}, legacy, ""},
		// older format: output already includes reasoning; also in a JSON file, counted once
		{"ses_fixture_old", "msg_fixture_old1", 1760000001000, "nemotron-3-super-free", event.ProviderOther,
			event.Tokens{Input: 2000, Output: 300, Reasoning: 100, CacheRead: 2000}, old, "1.2.1"},
		// older format, output smaller than reasoning: reasoning is added
		{"ses_fixture_old", "msg_fixture_old2", 1760000003000, "nemotron-3-super-free", event.ProviderOther,
			event.Tokens{Input: 1000, Output: 50, Reasoning: 40}, old, "1.2.1"},
		// no path in the message: the session directory; gateway model attributed by name
		{"ses_fixture_old", "msg_fixture_old3", 1760000005000, "gpt-5.4", event.ProviderOpenAI,
			event.Tokens{Input: 700, Output: 70}, old, "1.2.1"},
		// current format: visible output + reasoning
		{"ses_fixture_new", "msg_fixture_new1", 1764500001000, "claude-sonnet-4-6", event.ProviderAnthropic,
			event.Tokens{Input: 1000, Output: 250, Reasoning: 50, CacheRead: 8000, CacheWrite: 100}, api, "1.17.9"},
		// failed after usage was recorded: still counted
		{"ses_fixture_new", "msg_fixture_new2", 1764500010000, "claude-sonnet-4-6", event.ProviderAnthropic,
			event.Tokens{Input: 300, Output: 20, CacheRead: 9000}, api, "1.17.9"},
		{"ses_fixture_new", "msg_fixture_new4", 1764500030000, "minimax-m2.5-free", event.ProviderOther,
			event.Tokens{Input: 500, CacheRead: 5000}, api, "1.17.9"},
	}
	if len(events) != len(tests) {
		t.Fatalf("got %d events, want %d", len(events), len(tests))
	}
	for i, tt := range tests {
		t.Run(tt.msg, func(t *testing.T) {
			e := events[i]
			if e.EventID != event.LocalID(event.SourceOpenCodeLocal, tt.session, tt.msg) {
				t.Errorf("event_id does not match %s/%s", tt.session, tt.msg)
			}
			if !e.OccurredAt.Equal(time.UnixMilli(tt.ms)) || e.Model != tt.model || e.Provider != tt.provider ||
				e.Tokens != tt.tok || e.Repo != tt.repo || e.SourceVersion != tt.ver || e.SessionID != tt.session ||
				e.Tool != event.ToolOpenCode || e.BillingMode != event.BillingUnknown || e.CostReportedUSD != nil {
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
	home, _ := install(t)
	var raw []byte
	_ = filepath.WalkDir(fixtureRoot, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasSuffix(p, "golden.json") {
			b, _ := os.ReadFile(p)
			raw = append(raw, b...)
		}
		return nil
	})
	planted := slices.Compact(slices.Sorted(slices.Values(regexp.MustCompile(`CANARY_[A-Za-z_]+`).FindAllString(string(raw), -1))))
	if len(planted) < 15 {
		t.Fatalf("fixtures plant only %d canaries", len(planted))
	}
	s := testSource()
	s.Repo = nil // the real resolver must not leak paths either
	out, err := json.Marshal(readAll(t, s, env(home, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range planted {
		if bytes.Contains(out, []byte(c)) {
			t.Errorf("content leaked into events: %s", c)
		}
	}
}

func TestDatabaseCursor(t *testing.T) {
	_, dbPath := install(t)
	s := testSource()
	ctx := context.Background()

	first, cur, err := s.Read(ctx, dbPath, sources.Cursor{})
	if err != nil || len(first) != 6 || cur.Offset != 1764500031000 {
		t.Fatalf("first read: %d events, cursor %d, %v", len(first), cur.Offset, err)
	}
	if again, cur2, err := s.Read(ctx, dbPath, cur); err != nil || len(again) != 0 || cur2 != cur {
		t.Errorf("nothing changed: %d events, cursor %d, %v", len(again), cur2.Offset, err)
	}

	// OpenCode is still running: a streaming message gets its usage, and a new one starts
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range []string{
		`UPDATE message SET time_updated = 1764500040000, data = json_set(data, '$.tokens.input', 400, '$.tokens.output', 40) WHERE id = 'msg_fixture_new3'`,
		`INSERT INTO message VALUES ('msg_fixture_new5', 'ses_fixture_new', 1764500050000, 1764500050000,
		  '{"role":"assistant","time":{"created":1764500050000},"modelID":"claude-sonnet-4-6","providerID":"anthropic","tokens":{"input":0,"output":0,"reasoning":0,"cache":{"read":0,"write":0}}}')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	second, cur3, err := s.Read(ctx, dbPath, cur)
	if err != nil || len(second) != 2 || cur3.Offset != 1764500050000 {
		t.Fatalf("after updates: %d events, cursor %d, %v", len(second), cur3.Offset, err)
	}
	// the message at the old cursor time is read again (a write in the same
	// millisecond may have landed after the last read); its event_id is unchanged
	if e := second[0]; e.EventID != event.LocalID(event.SourceOpenCodeLocal, "ses_fixture_new", "msg_fixture_new4") {
		t.Errorf("boundary message: %+v", e)
	}
	if e := second[1]; e.EventID != event.LocalID(event.SourceOpenCodeLocal, "ses_fixture_new", "msg_fixture_new3") ||
		e.Tokens != (event.Tokens{Input: 400, Output: 40}) {
		t.Errorf("updated message: %+v", e)
	}
}

func TestFileCursor(t *testing.T) {
	home, _ := install(t)
	path := filepath.Join(home, ".local", "share", "opencode", "storage", "message", "ses_fixture_legacy", "msg_fixture_legacy1.json")
	s := testSource()
	evs, cur, err := s.Read(context.Background(), path, sources.Cursor{})
	if err != nil || len(evs) != 1 {
		t.Fatalf("first read: %d events, %v", len(evs), err)
	}
	if again, cur2, _ := s.Read(context.Background(), path, cur); len(again) != 0 || cur2 != cur {
		t.Errorf("an unchanged file was read again")
	}
}

func TestDatabaseUnchanged(t *testing.T) {
	_, dbPath := install(t)
	before, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := testSource().Read(context.Background(), dbPath, sources.Cursor{}); err != nil {
		t.Fatal(err)
	}
	if after, _ := os.ReadFile(dbPath); !bytes.Equal(before, after) {
		t.Error("reading changed the database")
	}
}

func TestOutput(t *testing.T) {
	n := func(v int64) *int64 { return &v }
	tests := []struct {
		name string
		tok  tokens
		want int64
	}{
		{"current: separate", tokens{Total: n(1250), Input: 1000, Output: 200, Reasoning: 50}, 250},
		{"old: included", tokens{Total: n(1200), Input: 1000, Output: 200, Reasoning: 50}, 200},
		{"old total, output < reasoning", tokens{Total: n(1010), Input: 1000, Output: 10, Reasoning: 40}, 50},
		{"no total", tokens{Input: 1000, Output: 200, Reasoning: 50}, 250},
		{"no reasoning", tokens{Total: n(1200), Input: 1000, Output: 200}, 200},
		{"negative", tokens{Output: -5, Reasoning: -1}, 0},
	}
	for _, tt := range tests {
		if got := tt.tok.output(); got != tt.want {
			t.Errorf("%s: output() = %d, want %d", tt.name, got, tt.want)
		}
	}
}

func TestDetect(t *testing.T) {
	root := t.TempDir()
	write := func(p string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	home := filepath.Join(root, "home")
	def := filepath.Join(home, ".local", "share", "opencode")
	db := write(filepath.Join(def, "opencode.db"))
	write(filepath.Join(def, "opencode.db-wal"))
	beta := write(filepath.Join(def, "opencode-preview.db"))
	msg := write(filepath.Join(def, "storage", "message", "ses_a", "msg_a.json"))
	write(filepath.Join(def, "storage", "part", "msg_a", "prt_a.json"))
	custom := write(filepath.Join(def, "custom", "mine.sqlite"))
	xdg := filepath.Join(root, "xdg")
	xdb := write(filepath.Join(xdg, "opencode", "opencode.db"))

	tests := []struct {
		name string
		vars map[string]string
		want []string
	}{
		{"default", nil, []string{db, beta, msg}},
		{"OPENCODE_DB relative", map[string]string{"OPENCODE_DB": filepath.Join("custom", "mine.sqlite")}, []string{db, beta, msg, custom}},
		{"OPENCODE_DB in memory", map[string]string{"OPENCODE_DB": ":memory:"}, []string{db, beta, msg}},
		{"XDG_DATA_HOME", map[string]string{"XDG_DATA_HOME": xdg}, []string{xdb}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := (&Source{}).Detect(env(home, tt.vars))
			if err != nil {
				t.Fatal(err)
			}
			if want := slices.Sorted(slices.Values(tt.want)); !slices.Equal(got, want) {
				t.Errorf("Detect = %v, want %v", got, want)
			}
		})
	}
	if got, err := (&Source{}).Detect(env(t.TempDir(), nil)); err != nil || len(got) != 0 {
		t.Errorf("no install: %v, %v", got, err)
	}
}
