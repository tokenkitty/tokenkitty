package api

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

type fakeIngest struct {
	device store.Device
	events []event.UsageEvent
	err    error
}

func (f *fakeIngest) Ingest(_ context.Context, d store.Device, evs []event.UsageEvent) (store.IngestResult, error) {
	if f.err != nil {
		return store.IngestResult{}, f.err
	}
	f.device, f.events = d, evs
	return store.IngestResult{Accepted: len(evs)}, nil
}

var ingestToken = auth.NewDeviceToken()

func ingestHandlerFor(f *fakeIngest) http.Handler {
	return NewHandler(Options{
		Logger: slog.New(slog.DiscardHandler),
		Ready:  func(context.Context) error { return nil },
		Devices: &fakeDevices{devices: map[string]store.Device{
			auth.Hash(ingestToken): {ID: "dev-1", ActorID: "actor-1"},
		}},
		Ingest: f,
	})
}

func testEvent(msg string) map[string]any {
	e := event.UsageEvent{
		EventID: event.LocalID(event.SourceClaudeCodeLocal, msg, "req"), Source: event.SourceClaudeCodeLocal,
		Tool: event.ToolClaudeCode, Origin: event.OriginLocal, Granularity: event.GranularityTurn,
		OccurredAt: time.Date(2026, 11, 27, 10, 0, 0, 0, time.UTC), Model: "claude-opus-5-5",
		Provider: event.ProviderAnthropic, Tokens: event.Tokens{Output: 10}, Requests: 1,
		BillingMode: event.BillingUnknown, CollectorVersion: "0.0.0-test",
	}
	b, _ := json.Marshal(e)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return m
}

func sendEvents(h http.Handler, token string, body []byte, gz bool) *httptest.ResponseRecorder {
	if gz {
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		_, _ = w.Write(body)
		_ = w.Close()
		body = buf.Bytes()
	}
	req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/events", bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if gz {
		req.Header.Set("Content-Encoding", "gzip")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func eventsBody(events ...map[string]any) []byte {
	b, _ := json.Marshal(map[string]any{"events": events})
	return b
}

func TestIngestAccepts(t *testing.T) {
	for _, gz := range []bool{false, true} {
		f := &fakeIngest{}
		rec := sendEvents(ingestHandlerFor(f), ingestToken, eventsBody(testEvent("a"), testEvent("b")), gz)
		if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"accepted":2,"duplicates":0,"rejected":[]}` {
			t.Fatalf("gzip=%v: %d %s", gz, rec.Code, rec.Body)
		}
		// the device comes from the token
		if f.device.ID != "dev-1" || len(f.events) != 2 {
			t.Errorf("gzip=%v: store got device %+v and %d events", gz, f.device, len(f.events))
		}
	}
}

func TestIngestRejectsSomeEvents(t *testing.T) {
	bad := testEvent("bad")
	bad["tool"] = "codex" // wrong tool for this source
	api := testEvent("api")
	api["origin"] = "api"
	api["source"] = "cursor_api"
	api["tool"] = "cursor"
	api["provider"] = "cursor"
	api["collector_version"] = nil

	f := &fakeIngest{}
	rec := sendEvents(ingestHandlerFor(f), ingestToken, eventsBody(testEvent("ok"), bad, api), false)
	var resp ingestResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil || rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if resp.Accepted != 1 || len(resp.Rejected) != 2 || len(f.events) != 1 {
		t.Fatalf("response %+v, stored %d", resp, len(f.events))
	}
	if resp.Rejected[0].Index != 1 || !strings.HasPrefix(resp.Rejected[0].Reason, "tool:") {
		t.Errorf("rejected[0] = %+v", resp.Rejected[0])
	}
	if resp.Rejected[1].Index != 2 || !strings.HasPrefix(resp.Rejected[1].Reason, "origin:") {
		t.Errorf("rejected[1] = %+v", resp.Rejected[1])
	}
}

func TestIngestRefusesRequest(t *testing.T) {
	withPrompt := testEvent("p")
	withPrompt["prompt"] = "CANARY_PROMPT_7f3a"
	withDevice := testEvent("d")
	withDevice["device_id"] = "0192f0c4-0000-7000-8000-000000000000"
	withActor := testEvent("x")
	withActor["actor"] = map[string]string{"email": "someone@example.com"}

	many := make([]map[string]any, maxIngestEvents+1)
	for i := range many {
		many[i] = testEvent("m")
	}
	bomb := bytes.Repeat([]byte(" "), maxIngestUnzipped+10) // compresses to a few KB

	tests := []struct {
		name   string
		token  string
		body   []byte
		gz     bool
		status int
		code   string
		detail string
	}{
		{"no token", "", eventsBody(testEvent("a")), false, 401, "unauthorized", ""},
		{"prompt field", ingestToken, eventsBody(testEvent("a"), withPrompt), false, 400, "invalid_field", `unknown field \"prompt\" in events[1]`},
		{"device_id field", ingestToken, eventsBody(withDevice), false, 400, "invalid_field", `unknown field \"device_id\" in events[0]`},
		{"actor field", ingestToken, eventsBody(withActor), false, 400, "invalid_field", `unknown field \"actor\" in events[0]`},
		{"envelope field", ingestToken, []byte(`{"events":[],"device":"x"}`), false, 400, "invalid_field", ""},
		{"too many events", ingestToken, eventsBody(many...), true, 413, "too_large", ""},
		{"zip bomb", ingestToken, bomb, true, 413, "too_large", ""},
		{"bad gzip", ingestToken, []byte("not gzip"), false, 400, "invalid_json", ""},
		{"not json", ingestToken, []byte("hello"), false, 400, "invalid_json", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeIngest{}
			rec := sendEvents(ingestHandlerFor(f), tt.token, tt.body, tt.gz)
			if rec.Code != tt.status || !strings.Contains(rec.Body.String(), `"code":"`+tt.code+`"`) ||
				!strings.Contains(rec.Body.String(), tt.detail) {
				t.Errorf("got %d %s, want %d %s %s", rec.Code, rec.Body, tt.status, tt.code, tt.detail)
			}
			if strings.Contains(rec.Body.String(), "CANARY") {
				t.Error("response echoes event content")
			}
			if len(f.events) != 0 {
				t.Error("events were stored from a refused request")
			}
		})
	}

	t.Run("gzip header with invalid gzip", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/ingest/events", strings.NewReader("nope"))
		req.Header.Set("Authorization", "Bearer "+ingestToken)
		req.Header.Set("Content-Encoding", "gzip")
		rec := httptest.NewRecorder()
		ingestHandlerFor(&fakeIngest{}).ServeHTTP(rec, req)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "invalid_gzip") {
			t.Errorf("got %d %s", rec.Code, rec.Body)
		}
	})
}

func TestIngestStoreFailure(t *testing.T) {
	rec := sendEvents(ingestHandlerFor(&fakeIngest{err: errors.New("db down")}), ingestToken, eventsBody(testEvent("a")), false)
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "db down") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}
