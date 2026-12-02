package agent

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/client"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/collector/sources/claudecode"
	"github.com/tokenkitty/tokenkitty/collector/state"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// fakeServer stores events by event_id like the real server, and can be "down".
type fakeServer struct {
	mu       sync.Mutex
	down     bool
	revoked  bool
	refuse   bool           // answer 400 to every batch
	events   map[string]int // event_id -> times received
	requests int
}

func (f *fakeServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests++
	switch {
	case f.down:
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	case f.revoked:
		w.WriteHeader(http.StatusUnauthorized)
		return
	case f.refuse:
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"code":"invalid_field","message":"unknown field"}}`))
		return
	}
	zr, err := gzip.NewReader(r.Body)
	if err != nil || r.Header.Get("Content-Encoding") != "gzip" || r.Header.Get("Authorization") != "Bearer tk_dev_test" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	var body struct{ Events []event.UsageEvent }
	_ = json.NewDecoder(zr).Decode(&body)
	acc, dup := 0, 0
	for _, e := range body.Events {
		if f.events[e.EventID] > 0 {
			dup++
		} else {
			acc++
		}
		f.events[e.EventID]++
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"accepted": acc, "duplicates": dup, "rejected": []any{}})
}

// setup copies the Claude Code fixtures to a temp dir and returns an agent reading them.
func setup(t *testing.T) (*Agent, *fakeServer, string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "claude")
	copyDir(t, "../../fixtures/claude_code/projects", filepath.Join(root, "projects"))

	db, err := state.Open(state.Path(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	fake := &fakeServer{events: map[string]int{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)

	a := &Agent{
		Sources: []sources.Source{&claudecode.Source{CollectorVersion: "0.0.0-test"}},
		Env: sources.Env{Home: t.TempDir(), Getenv: func(k string) string {
			if k == "CLAUDE_CONFIG_DIR" {
				return root
			}
			return ""
		}},
		State:  db,
		Client: client.New(srv.URL, "tk_dev_test"),
		Log:    slog.New(slog.DiscardHandler),
		Now:    func() time.Time { return time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC) },
	}
	return a, fake, root
}

func copyDir(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		dst := filepath.Join(to, rel)
		if d.IsDir() {
			return os.MkdirAll(dst, 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o600)
	})
	if err != nil {
		t.Fatal(err)
	}
}

const fixtureEvents = 5 // distinct events in the Claude Code fixtures

func TestScanAndSync(t *testing.T) {
	a, fake, root := setup(t)
	ctx := context.Background()

	res, err := a.Scan(ctx, time.Time{})
	// the forked session file repeats one message, so 6 events are read and 5 are distinct
	if err != nil || res.Files != 3 || res.Events != fixtureEvents+1 {
		t.Fatalf("first scan: %+v %v", res, err)
	}
	flushed, err := a.Sync(ctx, true)
	if err != nil || flushed.Accepted != fixtureEvents || flushed.Duplicates != 1 {
		t.Fatalf("first sync: %+v %v", flushed, err)
	}

	// nothing new: nothing read, nothing sent
	requests := fake.requests
	if res, _ := a.Scan(ctx, time.Time{}); res.Events != 0 {
		t.Errorf("rescan read %d events", res.Events)
	}
	if _, err := a.Sync(ctx, true); err != nil || fake.requests != requests {
		t.Errorf("empty sync sent %d requests, %v", fake.requests-requests, err)
	}

	// a new line in a session file is picked up on its own
	session := filepath.Join(root, "projects", "-home-dev-acme-api", "1b2c3d4e-0000-4000-8000-000000000002.jsonl")
	appendLine(t, session, `{"type":"assistant","sessionId":"1b2c3d4e-0000-4000-8000-000000000002","requestId":"req_new","timestamp":"2026-11-30T09:00:00Z","version":"2.1.330","message":{"id":"msg_new","model":"claude-opus-5-5","usage":{"input_tokens":1,"output_tokens":5}}}`)
	if res, _ := a.Scan(ctx, time.Time{}); res.Events != 1 {
		t.Errorf("scan after append read %d events, want 1", res.Events)
	}
	if out, err := a.Sync(ctx, true); err != nil || out.Accepted != 1 {
		t.Errorf("sync after append: %+v %v", out, err)
	}
	if len(fake.events) != fixtureEvents+1 {
		t.Errorf("server has %d distinct events, want %d", len(fake.events), fixtureEvents+1)
	}
}

// TestRescan: --rescan reads files already read and sends their events again;
// the server sees them as known, and the next normal scan reads nothing.
func TestRescan(t *testing.T) {
	a, fake, _ := setup(t)
	ctx := context.Background()
	if _, err := a.Scan(ctx, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Sync(ctx, true); err != nil {
		t.Fatal(err)
	}

	a.Rescan = true
	res, err := a.Scan(ctx, time.Time{})
	if err != nil || res.Events != fixtureEvents+1 {
		t.Fatalf("rescan: %+v %v", res, err)
	}
	out, err := a.Sync(ctx, true)
	if err != nil || out.Accepted != 0 || out.Duplicates != fixtureEvents+1 {
		t.Errorf("sync after rescan: %+v %v", out, err)
	}
	if len(fake.events) != fixtureEvents {
		t.Errorf("server has %d distinct events, want %d", len(fake.events), fixtureEvents)
	}

	a.Rescan = false
	if res, _ := a.Scan(ctx, time.Time{}); res.Events != 0 {
		t.Errorf("normal scan after a rescan read %d events", res.Events)
	}
}

func appendLine(t *testing.T, path, line string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString(line + "\n"); err != nil {
		t.Fatal(err)
	}
}

// TestBufferWhileServerDown is the M1.4 acceptance path.
func TestBufferWhileServerDown(t *testing.T) {
	a, fake, _ := setup(t)
	ctx := context.Background()
	fake.down = true

	if _, err := a.Scan(ctx, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if _, err := a.Sync(ctx, false); err == nil {
		t.Fatal("sync succeeded with the server down")
	}
	st, _ := a.State.LoadSync(ctx)
	if st.Failures != 1 || st.LastError == "" || !st.NextAttemptAt.After(a.Now()) {
		t.Errorf("after a failure: %+v", st)
	}
	if _, queued, _, _ := a.State.Status(ctx); queued != fixtureEvents+1 {
		t.Errorf("queued = %d", queued)
	}

	// still in backoff: a scheduled sync does not even try
	requests := fake.requests
	if _, err := a.Sync(ctx, false); err != nil || fake.requests != requests {
		t.Errorf("sync during backoff made %d requests, %v", fake.requests-requests, err)
	}

	// the server comes back; after the backoff everything goes through once
	fake.down = false
	later := st.NextAttemptAt.Add(time.Second)
	a.Now = func() time.Time { return later }
	out, err := a.Sync(ctx, false)
	if err != nil || out.Accepted != fixtureEvents {
		t.Fatalf("sync after recovery: %+v %v", out, err)
	}
	if _, queued, _, _ := a.State.Status(ctx); queued != 0 {
		t.Errorf("queued after recovery = %d", queued)
	}
	if st, _ := a.State.LoadSync(ctx); st.Failures != 0 || st.LastError != "" || !st.LastSuccessAt.Equal(later) {
		t.Errorf("sync state after recovery: %+v", st)
	}
	if len(fake.events) != fixtureEvents {
		t.Errorf("server has %d distinct events, want %d", len(fake.events), fixtureEvents)
	}
}

func TestRevokedKeepsQueue(t *testing.T) {
	a, fake, _ := setup(t)
	ctx := context.Background()
	fake.revoked = true
	_, _ = a.Scan(ctx, time.Time{})
	if _, err := a.Sync(ctx, true); !errors.Is(err, ErrRevoked) {
		t.Fatalf("err = %v, want ErrRevoked", err)
	}
	if _, queued, _, _ := a.State.Status(ctx); queued != fixtureEvents+1 {
		t.Errorf("events lost after a 401: queued = %d", queued)
	}
}

func TestRefusedBatchIsDiscarded(t *testing.T) {
	a, fake, _ := setup(t)
	ctx := context.Background()
	fake.refuse = true
	_, _ = a.Scan(ctx, time.Time{})
	out, err := a.Sync(ctx, true)
	if err != nil || out.Discarded != fixtureEvents+1 {
		t.Fatalf("sync: %+v %v", out, err)
	}
	if _, queued, _, _ := a.State.Status(ctx); queued != 0 {
		t.Errorf("a refused batch stayed queued: %d", queued)
	}
	if st, _ := a.State.LoadSync(ctx); st.Dropped != int64(fixtureEvents+1) {
		t.Errorf("dropped counter = %d", st.Dropped)
	}
}

func TestDryRunChangesNothing(t *testing.T) {
	a, fake, _ := setup(t)
	ctx := context.Background()
	var out bytes.Buffer
	n, err := a.DryRun(ctx, time.Time{}, &out)
	if err != nil || n != fixtureEvents+1 {
		t.Fatalf("dry run: %d %v", n, err)
	}
	if strings.Count(out.String(), "\n") != n || strings.Contains(out.String(), "CANARY") {
		t.Errorf("dry run output:\n%s", out.String())
	}
	if fake.requests != 0 {
		t.Error("dry run contacted the server")
	}
	if _, queued, _, _ := a.State.Status(ctx); queued != 0 {
		t.Errorf("dry run queued %d events", queued)
	}
	// a real scan afterwards still finds everything
	if res, _ := a.Scan(ctx, time.Time{}); res.Events != fixtureEvents+1 {
		t.Errorf("scan after dry run read %d events", res.Events)
	}
}

func TestSince(t *testing.T) {
	a, _, _ := setup(t)
	ctx := context.Background()
	// fixtures are from 2026-11-27 08:00-08:33; keep only events from 08:30
	res, err := a.Scan(ctx, time.Date(2026, 11, 27, 8, 30, 0, 0, time.UTC))
	if err != nil || res.Events != 3 {
		t.Fatalf("scan since 08:30: %+v %v", res, err)
	}
	// the cursor moved anyway, so older lines are not read again later
	if res, _ := a.Scan(ctx, time.Time{}); res.Events != 0 {
		t.Errorf("rescan read %d events", res.Events)
	}
}

func TestBackoff(t *testing.T) {
	prev := time.Duration(0)
	for n := 1; n <= 12; n++ {
		d := Backoff(n)
		if d < 27*time.Second || d > 33*time.Minute {
			t.Errorf("Backoff(%d) = %v out of range", n, d)
		}
		if n <= 6 && d < prev/2 {
			t.Errorf("Backoff(%d) = %v did not grow from %v", n, d, prev)
		}
		prev = d
	}
}
