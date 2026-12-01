package state

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

func open(t *testing.T) *DB {
	t.Helper()
	s, err := Open(Path(t.TempDir()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func ev(id string, at time.Time) event.UsageEvent {
	return event.UsageEvent{EventID: id, Source: event.SourceClaudeCodeLocal, OccurredAt: at, Tokens: event.Tokens{Output: 1}}
}

const src = event.SourceClaudeCodeLocal

func TestCursorsAndQueue(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	at := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

	if c, err := s.Cursor(ctx, src, "a.jsonl"); err != nil || c.Offset != 0 {
		t.Fatalf("new cursor = %+v, %v", c, err)
	}
	if _, err := s.Commit(ctx, src, "a.jsonl", sources.Cursor{Offset: 120}, []event.UsageEvent{ev("e1", at), ev("e2", at.Add(time.Hour))}, at); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Commit(ctx, src, "b.jsonl", sources.Cursor{Offset: 40}, []event.UsageEvent{ev("e3", at)}, at); err != nil {
		t.Fatal(err)
	}
	if c, _ := s.Cursor(ctx, src, "a.jsonl"); c.Offset != 120 {
		t.Errorf("cursor a = %d", c.Offset)
	}

	q, err := s.Pending(ctx, 2)
	if err != nil || len(q) != 2 {
		t.Fatalf("pending = %d, %v", len(q), err)
	}
	var first event.UsageEvent
	if err := json.Unmarshal(q[0].Payload, &first); err != nil || first.EventID != "e1" {
		t.Errorf("oldest queued = %+v, %v", first, err)
	}
	if err := s.Remove(ctx, []int64{q[0].ID, q[1].ID}); err != nil {
		t.Fatal(err)
	}
	stats, queued, _, err := s.Status(ctx)
	if err != nil || queued != 1 || len(stats) != 1 || stats[0].EventsRead != 3 || !stats[0].LastEventAt.Equal(at.Add(time.Hour)) {
		t.Errorf("status: %+v queued=%d %v", stats, queued, err)
	}
}

func TestCommitIsAtomic(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	// a failed commit leaves neither the events nor the cursor
	if _, err := s.Commit(cancelled, src, "a.jsonl", sources.Cursor{Offset: 99}, []event.UsageEvent{ev("e1", time.Now())}, time.Now()); err == nil {
		t.Fatal("commit with a cancelled context succeeded")
	}
	if c, _ := s.Cursor(ctx, src, "a.jsonl"); c.Offset != 0 {
		t.Errorf("cursor moved after a failed commit: %d", c.Offset)
	}
	if _, queued, _, _ := s.Status(ctx); queued != 0 {
		t.Errorf("%d events queued after a failed commit", queued)
	}
}

func TestQueueCapDropsOldest(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	at := time.Now()
	one, _ := json.Marshal(ev("e000", at))
	s.MaxQueueBytes = int64(len(one)) * 10 // room for about 10 events

	total := 0
	for i := range 25 {
		dropped, err := s.Commit(ctx, src, "a.jsonl", sources.Cursor{Offset: int64(i)}, []event.UsageEvent{ev(fmt.Sprintf("e%03d", i), at)}, at)
		if err != nil {
			t.Fatal(err)
		}
		total += dropped
	}
	_, queued, size, _ := s.Status(ctx)
	if size > s.MaxQueueBytes || queued+total != 25 || total == 0 {
		t.Fatalf("queued %d (%d bytes), dropped %d", queued, size, total)
	}
	q, _ := s.Pending(ctx, 1)
	var oldest event.UsageEvent
	_ = json.Unmarshal(q[0].Payload, &oldest)
	if oldest.EventID == "e000" {
		t.Error("the oldest event was kept; the newest should win")
	}
	if st, _ := s.LoadSync(ctx); st.Dropped != int64(total) {
		t.Errorf("dropped counter = %d, want %d", st.Dropped, total)
	}
}

func TestSyncState(t *testing.T) {
	s := open(t)
	ctx := context.Background()
	if st, err := s.LoadSync(ctx); err != nil || !st.LastSuccessAt.IsZero() {
		t.Fatalf("empty sync = %+v, %v", st, err)
	}
	want := Sync{
		LastAttemptAt: time.Unix(1_800_000_000, 0).UTC(), LastSuccessAt: time.Unix(1_799_999_000, 0).UTC(),
		NextAttemptAt: time.Unix(1_800_000_060, 0).UTC(), LastError: "server unreachable", Failures: 2, Sent: 18000,
	}
	if err := s.SaveSync(ctx, want); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LoadSync(ctx); err != nil || got != want {
		t.Errorf("LoadSync = %+v, %v\nwant %+v", got, err, want)
	}
}

func TestReopen(t *testing.T) {
	path := Path(t.TempDir())
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := s.Commit(ctx, src, "a.jsonl", sources.Cursor{Offset: 7}, []event.UsageEvent{ev("e1", time.Now())}, time.Now()); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if c, _ := s.Cursor(ctx, src, "a.jsonl"); c.Offset != 7 {
		t.Errorf("cursor after reopen = %d", c.Offset)
	}
}
