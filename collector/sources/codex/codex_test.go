package codex

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/tokenkitty/tokenkitty/collector/repo"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

var update = flag.Bool("update", false, "rewrite golden files")

const (
	fixtureRoot = "../../../fixtures/codex"
	newSession  = "019c0000-0000-7000-8000-00000000c0de"
	oldSession  = "0199aaaa-0000-7000-8000-0000000001d0"
)

var (
	newFile = filepath.Join(fixtureRoot, "sessions", "2026", "11", "27", "rollout-2026-11-27T08-00-00-"+newSession+".jsonl")
	oldFile = filepath.Join(fixtureRoot, "sessions", "2026", "03", "19", "rollout-2026-03-19T10-00-00-"+oldSession+".jsonl")
)

func testSource() *Source {
	return &Source{
		CollectorVersion: "0.0.0-test",
		Repo: func(cwd string) string {
			if cwd == "/home/dev/CANARY_PATH_api" {
				return "github.com/acme/api"
			}
			return repo.LocalID(cwd)
		},
	}
}

func env(codexHome string) sources.Env {
	return sources.Env{Home: filepath.Join(codexHome, "no-home"), Getenv: func(k string) string {
		if k == "CODEX_HOME" {
			return codexHome
		}
		return ""
	}}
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
	got, err := json.MarshalIndent(readAll(t, testSource(), env(fixtureRoot)), "", "  ")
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
	events := readAll(t, testSource(), env(fixtureRoot))
	if len(events) != 5 {
		t.Fatalf("got %d events, want 5", len(events))
	}
	ts := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	tests := []struct {
		turn    string // response id, or the running total for old logs
		session string
		at      time.Time
		model   string
		tok     event.Tokens
		billing event.BillingMode
		repo    string
	}{
		// old format: one event per change in the running total; the repeat and the null-info line add nothing
		{"total:5000:4000:0:100:20", oldSession, ts("2026-03-19T10:00:05Z"), "gpt-5.4",
			event.Tokens{Input: 1000, CacheRead: 4000, Output: 100, Reasoning: 20}, event.BillingUnknown, repo.LocalID("/home/dev/CANARY_PATH_scratch")},
		{"total:9000:7000:0:250:40", oldSession, ts("2026-03-19T10:01:09Z"), "gpt-5.4-mini",
			event.Tokens{Input: 2000 - 1000, CacheRead: 3000, Output: 150, Reasoning: 20}, event.BillingUnknown, repo.LocalID("/home/dev/CANARY_PATH_scratch")},
		// new format: one event per response record, including the compaction call the running total leaves out
		{"resp_fixture_1", newSession, ts("2026-11-27T08:00:05Z"), "gpt-5.6-sol",
			event.Tokens{Input: 2000, CacheRead: 8000, Output: 300, Reasoning: 100}, event.BillingSubscription, "github.com/acme/api"},
		{"resp_fixture_compaction", newSession, ts("2026-11-27T08:00:30Z"), "gpt-5.6-sol",
			event.Tokens{Input: 2000, CacheRead: 10000, Output: 2500}, event.BillingSubscription, "github.com/acme/api"},
		{"resp_fixture_3", newSession, ts("2026-11-27T08:00:40Z"), "gpt-5.6-sol",
			event.Tokens{Input: 1000, CacheRead: 14000, Output: 200, Reasoning: 50}, event.BillingSubscription, "github.com/acme/api"},
	}
	for i, tt := range tests {
		t.Run(tt.turn, func(t *testing.T) {
			e := events[i]
			if e.EventID != event.LocalID(event.SourceCodexLocal, tt.session, tt.turn) {
				t.Errorf("event_id does not match %s/%s", tt.session, tt.turn)
			}
			if !e.OccurredAt.Equal(tt.at) || e.Model != tt.model || e.Tokens != tt.tok || e.BillingMode != tt.billing ||
				e.Repo != tt.repo || e.SessionID != tt.session || e.Provider != event.ProviderOpenAI || e.Tool != event.ToolCodex {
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
	var raw []byte
	for _, f := range []string{newFile, oldFile} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		raw = append(raw, b...)
	}
	planted := slices.Compact(slices.Sorted(slices.Values(regexp.MustCompile(`CANARY_[A-Za-z_]+`).FindAllString(string(raw), -1))))
	if len(planted) < 15 {
		t.Fatalf("fixtures plant only %d canaries", len(planted))
	}
	out, err := json.Marshal(readAll(t, testSource(), env(fixtureRoot)))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range planted {
		if bytes.Contains(out, []byte(c)) {
			t.Errorf("content leaked into events: %s", c)
		}
	}
}

func TestReadIsIncremental(t *testing.T) {
	full, err := os.ReadFile(newFile)
	if err != nil {
		t.Fatal(err)
	}
	s := testSource()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "rollout-x.jsonl")

	// cut inside the compaction record: only the first response is complete
	cut := bytes.Index(full, []byte("resp_fixture_compaction"))
	if err := os.WriteFile(path, full[:cut], 0o600); err != nil {
		t.Fatal(err)
	}
	first, cur, err := s.Read(ctx, path, sources.Cursor{})
	if err != nil || len(first) != 1 || cur.Offset >= int64(cut) {
		t.Fatalf("partial read: %d events, cursor %d, %v", len(first), cur.Offset, err)
	}

	if err := os.WriteFile(path, full, 0o600); err != nil {
		t.Fatal(err)
	}
	second, cur2, err := s.Read(ctx, path, cur)
	if err != nil || len(second) != 2 {
		t.Fatalf("second read: %d events, %v", len(second), err)
	}
	// the later events still get the model and session from lines before the cursor
	for _, e := range second {
		if e.Model != "gpt-5.6-sol" || e.SessionID != newSession || e.Repo != "github.com/acme/api" {
			t.Errorf("incremental event lost context: %+v", e)
		}
	}
	if third, cur3, _ := s.Read(ctx, path, cur2); len(third) != 0 || cur3 != cur2 {
		t.Errorf("third read: %d events", len(third))
	}
}

func TestCompressedArchive(t *testing.T) {
	raw, err := os.ReadFile(oldFile)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	zpath := filepath.Join(dir, "sessions", "2026", "03", "19", "rollout-2026-03-19T10-00-00-"+oldSession+".jsonl.zst")
	if err := os.MkdirAll(filepath.Dir(zpath), 0o755); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw, _ := zstd.NewWriter(&buf)
	_, _ = zw.Write(raw)
	_ = zw.Close()
	if err := os.WriteFile(zpath, buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}

	s := testSource()
	plain, _, err := s.Read(context.Background(), oldFile, sources.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	zipped, cur, err := s.Read(context.Background(), zpath, sources.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(zipped) != 2 || !slices.EqualFunc(plain, zipped, func(a, b event.UsageEvent) bool { return a == b }) {
		t.Fatalf("compressed read differs:\n%+v\n%+v", zipped, plain)
	}
	if cur.Offset != int64(buf.Len()) {
		t.Errorf("archive cursor = %d, want the file size %d", cur.Offset, buf.Len())
	}
	if again, _, _ := s.Read(context.Background(), zpath, cur); len(again) != 0 {
		t.Errorf("an unchanged archive was read again: %d events", len(again))
	}
}

func TestDetect(t *testing.T) {
	root := t.TempDir()
	write := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	home := filepath.Join(root, "home")
	a := filepath.Join(home, ".codex", "sessions", "2026", "11", "27", "rollout-a.jsonl")
	b := filepath.Join(home, ".codex", "sessions", "2026", "03", "19", "rollout-b.jsonl.zst")
	other := filepath.Join(home, ".codex", "session_index.jsonl") // outside sessions/: not a session
	exports := filepath.Join(root, "exports")
	c := filepath.Join(exports, "exec-output.jsonl") // a folder without sessions/ is read directly
	for _, p := range []string{a, b, other, c, filepath.Join(home, ".codex", "sessions", "notes.txt")} {
		write(p)
	}

	s := &Source{}
	tests := []struct {
		name      string
		codexHome string
		want      []string
	}{
		{"default home", "", []string{a, b}},
		{"codex home list", filepath.Join(home, ".codex") + "," + exports, []string{a, b, c}},
		{"missing dir", filepath.Join(root, "nope"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := s.Detect(sources.Env{Home: home, Getenv: func(k string) string {
				if k == "CODEX_HOME" {
					return tt.codexHome
				}
				return ""
			}})
			if err != nil {
				t.Fatal(err)
			}
			if want := slices.Sorted(slices.Values(tt.want)); !slices.Equal(got, want) {
				t.Errorf("Detect = %v, want %v", got, want)
			}
		})
	}
}
