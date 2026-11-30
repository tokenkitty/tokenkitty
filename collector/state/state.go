// Package state keeps the collector's local state in a SQLite file: how far
// each log file has been read, and the events waiting to be sent (the offline
// buffer). Reading new events and moving the cursor happen in one transaction,
// so a crash never loses or repeats events.
package state

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, no CGO

	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// DefaultMaxQueueBytes caps the offline buffer. When it is full, the oldest
// events are dropped first.
const DefaultMaxQueueBytes = 50 << 20

// Path returns the state file location inside configDir (os.UserConfigDir()).
func Path(configDir string) string {
	return filepath.Join(configDir, "tokenkitty", "state.db")
}

// DB is the collector's state.
type DB struct {
	db            *sql.DB
	MaxQueueBytes int64
}

const schema = `
CREATE TABLE IF NOT EXISTS cursors (
  source TEXT NOT NULL,
  path   TEXT NOT NULL,
  offset INTEGER NOT NULL,
  PRIMARY KEY (source, path)
);
CREATE TABLE IF NOT EXISTS outbox (
  id        INTEGER PRIMARY KEY AUTOINCREMENT,
  source    TEXT NOT NULL,
  payload   BLOB NOT NULL,
  queued_at INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS source_stats (
  source        TEXT PRIMARY KEY,
  files         INTEGER NOT NULL DEFAULT 0,
  events_read   INTEGER NOT NULL DEFAULT 0,
  last_event_at INTEGER,
  last_scan_at  INTEGER,
  last_error    TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS meta (
  key   TEXT PRIMARY KEY,
  value TEXT NOT NULL
);`

// Open opens or creates the state file.
func Open(path string) (*DB, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("create state dir: %w", err)
	}
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)")
	if err != nil {
		return nil, fmt.Errorf("open state: %w", err)
	}
	db.SetMaxOpenConns(1) // one writer; keeps transactions simple
	if _, err := db.Exec(schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("prepare state %s: %w", path, err)
	}
	return &DB{db: db, MaxQueueBytes: DefaultMaxQueueBytes}, nil
}

// Close closes the state file.
func (s *DB) Close() error { return s.db.Close() }

// Cursor returns how far path has been read for source.
func (s *DB) Cursor(ctx context.Context, source event.Source, path string) (sources.Cursor, error) {
	var c sources.Cursor
	err := s.db.QueryRowContext(ctx, `SELECT offset FROM cursors WHERE source = ? AND path = ?`, string(source), path).Scan(&c.Offset)
	if errors.Is(err, sql.ErrNoRows) {
		return sources.Cursor{}, nil
	}
	if err != nil {
		return sources.Cursor{}, fmt.Errorf("read cursor: %w", err)
	}
	return c, nil
}

// Commit queues events read from path and moves its cursor, in one transaction.
// It returns how many of the oldest queued events were dropped to stay under MaxQueueBytes.
func (s *DB) Commit(ctx context.Context, source event.Source, path string, cur sources.Cursor, events []event.UsageEvent, at time.Time) (dropped int, err error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()

	var lastEvent int64
	for _, e := range events {
		payload, err := json.Marshal(e)
		if err != nil {
			return 0, fmt.Errorf("encode event: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO outbox (source, payload, queued_at) VALUES (?, ?, ?)`,
			string(source), payload, at.Unix()); err != nil {
			return 0, fmt.Errorf("queue event: %w", err)
		}
		lastEvent = max(lastEvent, e.OccurredAt.Unix())
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO cursors (source, path, offset) VALUES (?, ?, ?)
		ON CONFLICT (source, path) DO UPDATE SET offset = excluded.offset`, string(source), path, cur.Offset); err != nil {
		return 0, fmt.Errorf("save cursor: %w", err)
	}
	if len(events) > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO source_stats (source, events_read, last_event_at) VALUES (?, ?, ?)
			ON CONFLICT (source) DO UPDATE SET events_read = events_read + excluded.events_read,
			last_event_at = max(coalesce(last_event_at, 0), excluded.last_event_at)`,
			string(source), len(events), lastEvent); err != nil {
			return 0, fmt.Errorf("update stats: %w", err)
		}
	}
	if dropped, err = s.enforceCap(ctx, tx); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("commit state: %w", err)
	}
	return dropped, nil
}

// enforceCap drops the oldest queued events while the queue is over MaxQueueBytes.
func (s *DB) enforceCap(ctx context.Context, tx *sql.Tx) (int, error) {
	if s.MaxQueueBytes <= 0 {
		return 0, nil
	}
	dropped := 0
	for {
		var size int64
		if err := tx.QueryRowContext(ctx, `SELECT coalesce(sum(length(payload)), 0) FROM outbox`).Scan(&size); err != nil {
			return 0, err
		}
		if size <= s.MaxQueueBytes {
			break
		}
		res, err := tx.ExecContext(ctx, `DELETE FROM outbox WHERE id IN (SELECT id FROM outbox ORDER BY id LIMIT 200)`)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			break
		}
		dropped += int(n)
	}
	if dropped > 0 {
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('dropped_events', ?)
			ON CONFLICT (key) DO UPDATE SET value = CAST(CAST(value AS INTEGER) + ? AS TEXT)`,
			strconv.Itoa(dropped), dropped); err != nil {
			return 0, err
		}
	}
	return dropped, nil
}

// RecordScan stores what a scan of source found.
func (s *DB) RecordScan(ctx context.Context, source event.Source, files int, scanErr error, at time.Time) error {
	msg := ""
	if scanErr != nil {
		msg = scanErr.Error()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO source_stats (source, files, last_scan_at, last_error) VALUES (?, ?, ?, ?)
		ON CONFLICT (source) DO UPDATE SET files = excluded.files, last_scan_at = excluded.last_scan_at, last_error = excluded.last_error`,
		string(source), files, at.Unix(), msg)
	return err
}

// Queued is one event waiting to be sent.
type Queued struct {
	ID      int64
	Payload json.RawMessage
}

// Pending returns up to limit of the oldest queued events.
func (s *DB) Pending(ctx context.Context, limit int) ([]Queued, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, payload FROM outbox ORDER BY id LIMIT ?`, limit)
	if err != nil {
		return nil, fmt.Errorf("read queue: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []Queued
	for rows.Next() {
		var q Queued
		if err := rows.Scan(&q.ID, &q.Payload); err != nil {
			return nil, err
		}
		out = append(out, q)
	}
	return out, rows.Err()
}

// Remove deletes sent events from the queue.
func (s *DB) Remove(ctx context.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	args := make([]any, len(ids))
	marks := make([]string, len(ids))
	for i, id := range ids {
		args[i], marks[i] = id, "?"
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM outbox WHERE id IN (`+strings.Join(marks, ",")+`)`, args...) // #nosec G202 -- only "?" placeholders are joined
	return err
}

// Sync is the state of sending to the server.
type Sync struct {
	LastAttemptAt time.Time
	LastSuccessAt time.Time
	LastError     string
	Failures      int       // consecutive failed attempts
	NextAttemptAt time.Time // backoff: don't try before this
	Sent          int64     // events accepted or duplicate, all time
	Dropped       int64     // events dropped because the queue was full or the server refused them
}

// LoadSync returns the stored sync state.
func (s *DB) LoadSync(ctx context.Context) (Sync, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT key, value FROM meta`)
	if err != nil {
		return Sync{}, err
	}
	defer func() { _ = rows.Close() }()
	var st Sync
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return Sync{}, err
		}
		n, _ := strconv.ParseInt(v, 10, 64)
		switch k {
		case "last_attempt_at":
			st.LastAttemptAt = unixTime(n)
		case "last_success_at":
			st.LastSuccessAt = unixTime(n)
		case "next_attempt_at":
			st.NextAttemptAt = unixTime(n)
		case "last_error":
			st.LastError = v
		case "failures":
			st.Failures, _ = strconv.Atoi(v) // parsed at int size, so it cannot overflow
		case "sent":
			st.Sent = n
		case "dropped_events":
			st.Dropped = n
		}
	}
	return st, rows.Err()
}

// SaveSync stores the sync state.
func (s *DB) SaveSync(ctx context.Context, st Sync) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	for k, v := range map[string]string{
		"last_attempt_at": unixString(st.LastAttemptAt),
		"last_success_at": unixString(st.LastSuccessAt),
		"next_attempt_at": unixString(st.NextAttemptAt),
		"last_error":      st.LastError,
		"failures":        strconv.Itoa(st.Failures),
		"sent":            strconv.FormatInt(st.Sent, 10),
		"dropped_events":  strconv.FormatInt(st.Dropped, 10),
	} {
		if _, err := tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES (?, ?)
			ON CONFLICT (key) DO UPDATE SET value = excluded.value`, k, v); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

func unixTime(n int64) time.Time {
	if n == 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

func unixString(t time.Time) string {
	if t.IsZero() {
		return "0"
	}
	return strconv.FormatInt(t.Unix(), 10)
}

// SourceStats is what the collector knows about one source.
type SourceStats struct {
	Source      event.Source
	Files       int
	EventsRead  int64
	LastEventAt time.Time
	LastScanAt  time.Time
	LastError   string
}

// Status returns per-source stats and the queue size.
func (s *DB) Status(ctx context.Context) (stats []SourceStats, queued int, queuedBytes int64, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT source, files, events_read, coalesce(last_event_at, 0), coalesce(last_scan_at, 0), last_error
		FROM source_stats ORDER BY source`)
	if err != nil {
		return nil, 0, 0, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var st SourceStats
		var src string
		var lastEvent, lastScan int64
		if err := rows.Scan(&src, &st.Files, &st.EventsRead, &lastEvent, &lastScan, &st.LastError); err != nil {
			return nil, 0, 0, err
		}
		st.Source, st.LastEventAt, st.LastScanAt = event.Source(src), unixTime(lastEvent), unixTime(lastScan)
		stats = append(stats, st)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, err
	}
	err = s.db.QueryRowContext(ctx, `SELECT count(*), coalesce(sum(length(payload)), 0) FROM outbox`).Scan(&queued, &queuedBytes)
	return stats, queued, queuedBytes, err
}
