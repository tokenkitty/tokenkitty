package claudecode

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

	"github.com/tokenkitty/tokenkitty/collector/repo"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

var update = flag.Bool("update", false, "rewrite golden files")

const fixtureRoot = "../../../fixtures/claude_code"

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

func fixtureEnv(root string) sources.Env {
	return sources.Env{
		Home: filepath.Join(root, "no-home"),
		Getenv: func(k string) string {
			if k == "CLAUDE_CONFIG_DIR" {
				return root
			}
			return ""
		},
	}
}

// readAll reads every detected file the way the collector does and merges duplicates across files.
func readAll(t *testing.T, s *Source, env sources.Env) []event.UsageEvent {
	t.Helper()
	files, err := s.Detect(env)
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
	all = Dedupe(all)
	slices.SortFunc(all, func(a, b event.UsageEvent) int {
		if c := a.OccurredAt.Compare(b.OccurredAt); c != 0 {
			return c
		}
		return strings.Compare(a.EventID, b.EventID)
	})
	return all
}

func TestGolden(t *testing.T) {
	got, err := json.MarshalIndent(readAll(t, testSource(), fixtureEnv(fixtureRoot)), "", "  ")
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
	events := readAll(t, testSource(), fixtureEnv(fixtureRoot))
	byMsg := map[string]event.UsageEvent{}
	for _, e := range events {
		for _, m := range []string{"A", "B", "C", "D", "E"} {
			if e.EventID == event.LocalID(event.SourceClaudeCodeLocal, "msg_fixture_"+m, "req_fixture_"+m) {
				byMsg[m] = e
			}
		}
	}
	if len(events) != 5 || len(byMsg) != 5 {
		t.Fatalf("got %d events (%d known), want messages A-E once each", len(events), len(byMsg))
	}

	ts := func(s string) time.Time { v, _ := time.Parse(time.RFC3339, s); return v }
	tests := []struct {
		msg     string
		output  int64
		reason  int64
		write   int64
		write1h int64
		at      time.Time
		session string
		repo    string
		model   string
	}{
		// three streamed lines: final counts, first timestamp; all cache writes 1h
		{"A", 150, 40, 2000, 2000, ts("2026-11-27T08:00:05Z"), "1b2c3d4e-0000-4000-8000-000000000001", "github.com/acme/api", "claude-opus-5-5"},
		// copied into a forked session later: original session and time win; 5m cache writes
		{"B", 80, 0, 300, 0, ts("2026-11-27T08:01:00Z"), "1b2c3d4e-0000-4000-8000-000000000001", "github.com/acme/api", "claude-sonnet-5"},
		// subagent file
		{"C", 64, 0, 0, 0, ts("2026-11-27T08:00:20Z"), "1b2c3d4e-0000-4000-8000-000000000001", "github.com/acme/api", "claude-haiku-5-5"},
		// no git remote: hashed, model lowercased
		{"D", 420, 100, 5000, 0, ts("2026-11-27T08:32:00Z"), "1b2c3d4e-0000-4000-8000-000000000002", repo.LocalID("/home/dev/CANARY_PATH_scratch"), "claude-opus-5-5"},
		// 1h count above a total of zero (seen once in real logs): capped at the total
		{"E", 0, 0, 0, 0, ts("2026-11-27T08:33:00Z"), "1b2c3d4e-0000-4000-8000-000000000002", repo.LocalID("/home/dev/CANARY_PATH_scratch"), "claude-opus-5-5"},
	}
	for _, tt := range tests {
		t.Run(tt.msg, func(t *testing.T) {
			e := byMsg[tt.msg]
			if e.Tokens.Output != tt.output || e.Tokens.Reasoning != tt.reason || e.Tokens.CacheWrite != tt.write ||
				e.Tokens.CacheWrite1h != tt.write1h || !e.OccurredAt.Equal(tt.at) ||
				e.SessionID != tt.session || e.Repo != tt.repo || e.Model != tt.model {
				t.Errorf("got %+v", e)
			}
			if e.CostReportedUSD != nil || e.BillingMode != event.BillingUnknown {
				t.Errorf("cost or billing mode set: %+v", e)
			}
			if err := e.Validate(); err != nil {
				t.Errorf("invalid event: %v", err)
			}
		})
	}
}

// TestPrivacyCanary fails if any content planted in the fixtures reaches an event.
func TestPrivacyCanary(t *testing.T) {
	var raw []byte
	err := filepath.WalkDir(fixtureRoot+"/projects", func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			b, readErr := os.ReadFile(p)
			raw = append(raw, b...)
			return readErr
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	planted := slices.Compact(slices.Sorted(slices.Values(regexp.MustCompile(`CANARY_[A-Za-z_]+`).FindAllString(string(raw), -1))))
	if len(planted) < 20 {
		t.Fatalf("fixtures plant only %d canaries; every content field needs one", len(planted))
	}

	out, err := json.Marshal(readAll(t, testSource(), fixtureEnv(fixtureRoot)))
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
	src := filepath.Join(fixtureRoot, "projects", "-home-dev-acme-api", "1b2c3d4e-0000-4000-8000-000000000001.jsonl")
	full, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	s := testSource()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "session.jsonl")

	// cut in the middle of the line for message B
	cut := bytes.Index(full, []byte(`"msg_fixture_B"`))
	if err := os.WriteFile(path, full[:cut], 0o600); err != nil {
		t.Fatal(err)
	}
	first, cur, err := s.Read(ctx, path, sources.Cursor{})
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || cur.Offset >= int64(cut) {
		t.Fatalf("partial read: %d events, cursor %d (cut at %d)", len(first), cur.Offset, cut)
	}

	if err := os.WriteFile(path, full, 0o600); err != nil {
		t.Fatal(err)
	}
	second, cur2, err := s.Read(ctx, path, cur)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 || cur2.Offset != int64(len(full))-int64(len(lastLine(full))) {
		t.Fatalf("second read: %d events, cursor %d", len(second), cur2.Offset)
	}

	// nothing new: no events, cursor unchanged
	third, cur3, err := s.Read(ctx, path, cur2)
	if err != nil || len(third) != 0 || cur3 != cur2 {
		t.Fatalf("third read: %d events, cursor %v, err %v", len(third), cur3, err)
	}

	// file replaced by a shorter one: start over
	if err := os.WriteFile(path, full[:cut], 0o600); err != nil {
		t.Fatal(err)
	}
	again, _, err := s.Read(ctx, path, cur2)
	if err != nil || len(again) != 1 {
		t.Fatalf("after truncation: %d events, err %v", len(again), err)
	}
}

// lastLine returns the trailing part of b after its last newline but one,
// i.e. the final line if the file ends without a newline.
func lastLine(b []byte) []byte {
	trimmed := bytes.TrimSuffix(b, []byte("\n"))
	if len(trimmed) == len(b) {
		return b[bytes.LastIndexByte(b, '\n')+1:]
	}
	return nil
}

func TestDetect(t *testing.T) {
	home := t.TempDir()
	write := func(p string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	a := filepath.Join(home, ".claude", "projects", "p1", "s1.jsonl")
	b := filepath.Join(home, ".claude", "projects", "p1", "s1", "subagents", "agent-x.jsonl")
	c := filepath.Join(home, ".config", "claude", "projects", "p2", "s2.jsonl")
	custom := filepath.Join(home, "custom")
	d := filepath.Join(custom, "projects", "p3", "s3.jsonl")
	for _, p := range []string{a, b, c, d, filepath.Join(home, ".claude", "projects", "p1", "notes.txt")} {
		write(p)
	}

	s := &Source{}
	tests := []struct {
		name   string
		config string
		want   []string
	}{
		{"default dirs", "", []string{a, b, c}},
		{"config dir", custom, []string{d}},
		{"several config dirs", custom + ", " + filepath.Join(home, ".claude"), []string{a, b, d}},
		{"missing config dir", filepath.Join(home, "nope"), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := sources.Env{Home: home, Getenv: func(k string) string {
				if k == "CLAUDE_CONFIG_DIR" {
					return tt.config
				}
				return ""
			}}
			got, err := s.Detect(env)
			if err != nil {
				t.Fatal(err)
			}
			want := slices.Sorted(slices.Values(tt.want))
			if !slices.Equal(got, want) {
				t.Errorf("Detect = %v, want %v", got, want)
			}
		})
	}
}

func TestMerge(t *testing.T) {
	t0 := time.Date(2026, 11, 27, 8, 0, 0, 0, time.UTC)
	mk := func(at time.Time, out int64, session string) event.UsageEvent {
		return event.UsageEvent{EventID: "x", OccurredAt: at, SessionID: session, Tokens: event.Tokens{Output: out}}
	}
	tests := []struct {
		name        string
		in          []event.UsageEvent
		wantOut     int64
		wantAt      time.Time
		wantSession string
	}{
		{"streaming grows", []event.UsageEvent{mk(t0, 12, "s1"), mk(t0.Add(time.Second), 150, "s1")}, 150, t0, "s1"},
		{"later copy smaller", []event.UsageEvent{mk(t0, 150, "s1"), mk(t0.Add(time.Hour), 12, "s2")}, 150, t0, "s1"},
		{"copy read first", []event.UsageEvent{mk(t0.Add(time.Hour), 80, "fork"), mk(t0, 80, "orig")}, 80, t0, "orig"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Dedupe(tt.in)
			if len(got) != 1 {
				t.Fatalf("Dedupe returned %d events", len(got))
			}
			e := got[0]
			if e.Tokens.Output != tt.wantOut || !e.OccurredAt.Equal(tt.wantAt) || e.SessionID != tt.wantSession {
				t.Errorf("got output %d at %v session %s", e.Tokens.Output, e.OccurredAt, e.SessionID)
			}
		})
	}
}
