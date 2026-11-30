package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/config"
)

// ingestServer accepts device token tk_dev_secret and stores events by id.
type ingestServer struct {
	mu     sync.Mutex
	down   bool
	events map[string]bool
}

func (f *ingestServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.down {
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	if r.Header.Get("Authorization") != "Bearer tk_dev_secret" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	switch r.URL.Path {
	case "/api/v1/device":
		_, _ = w.Write([]byte(`{"device_id":"dev-1","enrolled_at":"2026-11-30T12:00:00Z"}`))
	case "/api/v1/ingest/events":
		zr, _ := gzip.NewReader(r.Body)
		var body struct {
			Events []struct {
				EventID string `json:"event_id"`
			}
		}
		_ = json.NewDecoder(zr).Decode(&body)
		acc, dup := 0, 0
		for _, e := range body.Events {
			if f.events[e.EventID] {
				dup++
			} else {
				acc++
				f.events[e.EventID] = true
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"accepted": acc, "duplicates": dup, "rejected": []any{}})
	default:
		http.NotFound(w, r)
	}
}

// enrolledDeps returns deps reading the fixtures, enrolled with a fake server.
func enrolledDeps(t *testing.T, out, errOut *bytes.Buffer) (deps, *ingestServer) {
	t.Helper()
	fake := &ingestServer{events: map[string]bool{}}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	d := testDeps(out, errOut)
	d.configDir = t.TempDir()
	if err := config.Save(config.Path(d.configDir), config.Config{Server: srv.URL, DeviceID: "dev-1", DeviceToken: "tk_dev_secret"}); err != nil {
		t.Fatal(err)
	}
	return d, fake
}

func TestScanCommand(t *testing.T) {
	var out, errOut bytes.Buffer
	d, fake := enrolledDeps(t, &out, &errOut)
	ctx := context.Background()

	if code := run(ctx, []string{"scan"}, d); code != 0 {
		t.Fatalf("scan: %d %s %s", code, out.String(), errOut.String())
	}
	if !strings.Contains(out.String(), "Read 6 new events from 3 files.") || !strings.Contains(out.String(), "5 new, 1 already known") {
		t.Errorf("output:\n%s", out.String())
	}
	if len(fake.events) != 5 {
		t.Errorf("server has %d events", len(fake.events))
	}

	out.Reset()
	if code := run(ctx, []string{"scan"}, d); code != 0 || !strings.Contains(out.String(), "Read 0 new events") {
		t.Errorf("second scan: %d\n%s", code, out.String())
	}
}

func TestScanDryRunWithoutEnrolling(t *testing.T) {
	var out, errOut bytes.Buffer
	d := testDeps(&out, &errOut)
	d.configDir = t.TempDir()
	if code := run(context.Background(), []string{"scan", "--dry-run"}, d); code != 0 {
		t.Fatalf("dry run: %d %s", code, errOut.String())
	}
	if lines := strings.Count(out.String(), "\n"); lines != 6 || !strings.Contains(errOut.String(), "Nothing was sent") {
		t.Errorf("%d lines; stderr %q", lines, errOut.String())
	}
	if strings.Contains(out.String(), "CANARY") {
		t.Error("dry run printed content")
	}
	// the real scan still needs enrollment
	if code := run(context.Background(), []string{"scan"}, d); code != 1 || !strings.Contains(errOut.String(), "not enrolled") {
		t.Errorf("scan without enrollment: %d %s", code, errOut.String())
	}
}

func TestStatusAndBuffering(t *testing.T) {
	var out, errOut bytes.Buffer
	d, fake := enrolledDeps(t, &out, &errOut)
	ctx := context.Background()

	if code := run(ctx, []string{"status"}, d); code != 0 || !strings.Contains(out.String(), "No scans yet") || !strings.Contains(out.String(), "Connection:  ok") {
		t.Fatalf("status before scanning: %d\n%s%s", code, out.String(), errOut.String())
	}

	// with the server down, scan keeps the events and exits non-zero
	fake.down = true
	out.Reset()
	if code := run(ctx, []string{"scan"}, d); code != 1 || !strings.Contains(out.String(), "6 events are saved") {
		t.Fatalf("scan while down: %d\n%s", code, out.String())
	}
	out.Reset()
	if code := run(ctx, []string{"status"}, d); code != 0 {
		t.Fatalf("status: %d %s", code, errOut.String())
	}
	for _, want := range []string{"Queue:       6 events waiting", "Last error:", "unreachable", "claude_code_local", "3", "6"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status lacks %q:\n%s", want, out.String())
		}
	}

	// the server comes back: the next scan sends the buffer
	fake.down = false
	out.Reset()
	if code := run(ctx, []string{"scan"}, d); code != 0 || !strings.Contains(out.String(), "5 new, 1 already known") {
		t.Fatalf("scan after recovery: %d\n%s", code, out.String())
	}
	out.Reset()
	if code := run(ctx, []string{"status", "--offline"}, d); code != 0 || !strings.Contains(out.String(), "Queue:       0 events waiting") || strings.Contains(out.String(), "Connection") {
		t.Errorf("status after recovery:\n%s", out.String())
	}
}

func TestDaemonRunsACycle(t *testing.T) {
	var out, errOut bytes.Buffer
	d, fake := enrolledDeps(t, &out, &errOut)
	logFile := filepath.Join(t.TempDir(), "logs", "collector.log")
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if code := run(ctx, []string{"daemon", "--interval", "1m", "--log-file", logFile}, d); code != 0 {
		t.Fatalf("daemon: %d %s", code, errOut.String())
	}
	if len(fake.events) != 5 {
		t.Errorf("daemon sent %d events", len(fake.events))
	}
	log, err := os.ReadFile(logFile)
	if err != nil || !strings.Contains(string(log), `"msg":"cycle done"`) || !strings.Contains(string(log), `"msg":"collector stopped"`) {
		t.Errorf("log: %v\n%s", err, log)
	}
}

func TestCommandErrors(t *testing.T) {
	tests := []struct {
		args []string
		want string
	}{
		{[]string{"status"}, "not enrolled"},
		{[]string{"daemon"}, "not enrolled"},
		{[]string{"daemon", "--interval", "5s"}, "at least 1m"},
		{[]string{"scan", "--since", "soon"}, "invalid --since"},
		{[]string{"install-service"}, "not enrolled"},
		{[]string{"uninstall-service", "now"}, "no arguments"},
	}
	for _, tt := range tests {
		var out, errOut bytes.Buffer
		d := testDeps(&out, &errOut)
		d.configDir = t.TempDir()
		if code := run(context.Background(), tt.args, d); code != 1 || !strings.Contains(errOut.String(), tt.want) {
			t.Errorf("run(%v) = %d %q, want 1 containing %q", tt.args, code, errOut.String(), tt.want)
		}
	}
}

func TestThousands(t *testing.T) {
	for n, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 18152: "18,152", -1234567: "-1,234,567"} {
		if got := thousands(n); got != want {
			t.Errorf("thousands(%d) = %q", n, got)
		}
	}
}
