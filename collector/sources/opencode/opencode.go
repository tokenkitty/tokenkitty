// Package opencode reads OpenCode usage from its local database.
//
// Format verified on OpenCode 1.1.65 to 1.17.9 on Windows 11 (see
// README.md). Current versions keep sessions in a SQLite database; older
// ones wrote one JSON file per message, which newer versions copy into the
// database. Both are read, and only allow-listed fields are extracted.
package opencode

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, no CGO

	"github.com/tokenkitty/tokenkitty/collector/repo"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// Source reads OpenCode usage.
type Source struct {
	// CollectorVersion is stamped on every event.
	CollectorVersion string
	// Repo maps a working directory to a repo identifier.
	// If nil, the git remote is resolved with repo.NewResolver.
	Repo func(dir string) string

	mu       sync.Mutex
	resolver func(string) string
}

var _ sources.Source = (*Source)(nil)

// Name returns the event source.
func (s *Source) Name() event.Source { return event.SourceOpenCodeLocal }

// dataDir is $XDG_DATA_HOME/opencode, else ~/.local/share/opencode (on every OS).
func dataDir(env sources.Env) string {
	if x := env.Getenv("XDG_DATA_HOME"); x != "" {
		return filepath.Join(x, "opencode")
	}
	return filepath.Join(env.Home, ".local", "share", "opencode")
}

// Detect returns the databases (opencode.db, opencode-<channel>.db, or the
// file named by OPENCODE_DB) and the message files of the older JSON storage.
func (s *Source) Detect(env sources.Env) ([]string, error) {
	dir := dataDir(env)
	var files []string
	dbs, err := filepath.Glob(filepath.Join(dir, "opencode*.db"))
	if err != nil {
		return nil, fmt.Errorf("scan %s: %w", dir, err)
	}
	files = append(files, dbs...)
	if v := env.Getenv("OPENCODE_DB"); v != "" && v != ":memory:" {
		if !filepath.IsAbs(v) {
			v = filepath.Join(dir, v)
		}
		if info, err := os.Stat(v); err == nil && !info.IsDir() {
			files = append(files, v)
		}
	}
	legacy := filepath.Join(dir, "storage", "message")
	err = filepath.WalkDir(legacy, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if !d.IsDir() && strings.HasSuffix(d.Name(), ".json") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("scan %s: %w", legacy, err)
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// Read returns the events in path after cursor.
//
// For a database, the cursor is the newest message time_updated (Unix ms)
// already read; messages updated at or after it are read again, and nothing is
// returned unless at least one is newer. A message file is read whole, and its
// cursor is the file size.
func (s *Source) Read(ctx context.Context, path string, cursor sources.Cursor) ([]event.UsageEvent, sources.Cursor, error) {
	if strings.HasSuffix(path, ".json") {
		return s.readFile(path, cursor)
	}
	return s.readDB(ctx, path, cursor)
}

// tokens is OpenCode's token record. input excludes cache reads and writes.
// Whether reasoning is part of output depends on the version: see Output.
type tokens struct {
	Total     *int64 `json:"total"`
	Input     int64  `json:"input"`
	Output    int64  `json:"output"`
	Reasoning int64  `json:"reasoning"`
	Cache     struct {
		Read  int64 `json:"read"`
		Write int64 `json:"write"`
	} `json:"cache"`
}

// output returns the billed output tokens, including reasoning.
//
// Current OpenCode stores visible output and reasoning separately. Versions
// up to 1.3 stored the provider's output count, which already included
// reasoning; their total then equals input + output + cache with reasoning
// left out. Output smaller than reasoning cannot include it.
func (t tokens) output() int64 {
	o, r := max(t.Output, 0), max(t.Reasoning, 0)
	if r > 0 && o >= r && t.Total != nil && *t.Total == t.Input+o+t.Cache.Read+t.Cache.Write {
		return o
	}
	return o + r
}

// message holds the allow-listed fields of one message.
type message struct {
	ID         string
	SessionID  string
	Role       string
	ModelID    string
	ProviderID string
	Created    int64 // Unix ms
	Tokens     *tokens
	Dir        string // used only to resolve the repo
	Version    string
}

// readDB reads messages updated at or after the cursor. Only allow-listed
// fields are extracted inside SQLite; message text, tool output, summaries,
// errors and system prompts never leave the database.
func (s *Source) readDB(ctx context.Context, path string, cursor sources.Cursor) ([]event.UsageEvent, sources.Cursor, error) {
	// read-only; not immutable, because OpenCode keeps recent writes in the WAL
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, cursor, fmt.Errorf("open opencode database: %w", err)
	}
	defer func() { _ = db.Close() }()

	rows, err := db.QueryContext(ctx, `
SELECT m.id, m.session_id, m.time_updated,
       coalesce(json_extract(m.data, '$.role'), ''),
       coalesce(json_extract(m.data, '$.modelID'), ''),
       coalesce(json_extract(m.data, '$.providerID'), ''),
       coalesce(json_extract(m.data, '$.time.created'), 0),
       json_extract(m.data, '$.tokens'),
       coalesce(json_extract(m.data, '$.path.cwd'), s.directory, ''),
       coalesce(s.version, '')
FROM message m LEFT JOIN session s ON s.id = m.session_id
WHERE m.time_updated >= ?
ORDER BY m.time_updated, m.id`, cursor.Offset)
	if err != nil {
		return nil, cursor, fmt.Errorf("query opencode messages: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var (
		msgs   []message
		newest = cursor.Offset
	)
	for rows.Next() {
		var (
			m       message
			updated int64
			created float64
			tok     sql.NullString
		)
		if err := rows.Scan(&m.ID, &m.SessionID, &updated, &m.Role, &m.ModelID, &m.ProviderID, &created, &tok, &m.Dir, &m.Version); err != nil {
			return nil, cursor, fmt.Errorf("read opencode message: %w", err)
		}
		newest = max(newest, updated)
		m.Created = int64(created)
		if tok.Valid {
			var t tokens
			if json.Unmarshal([]byte(tok.String), &t) == nil {
				m.Tokens = &t
			}
		}
		msgs = append(msgs, m)
	}
	if err := rows.Err(); err != nil {
		return nil, cursor, fmt.Errorf("read opencode messages: %w", err)
	}
	if newest == cursor.Offset && cursor.Offset != 0 {
		return nil, cursor, nil // only rows already read at the boundary
	}
	var out []event.UsageEvent
	for _, m := range msgs {
		if e, ok := s.event(m); ok {
			out = append(out, e)
		}
	}
	return out, sources.Cursor{Offset: newest}, nil
}

// fileMessage is the allow-listed part of an older per-message JSON file.
type fileMessage struct {
	ID         string  `json:"id"`
	SessionID  string  `json:"sessionID"`
	Role       string  `json:"role"`
	ModelID    string  `json:"modelID"`
	ProviderID string  `json:"providerID"`
	Tokens     *tokens `json:"tokens"`
	Time       struct {
		Created float64 `json:"created"`
	} `json:"time"`
	Path struct {
		Cwd string `json:"cwd"`
	} `json:"path"`
}

func (s *Source) readFile(path string, cursor sources.Cursor) ([]event.UsageEvent, sources.Cursor, error) {
	b, err := os.ReadFile(path) // #nosec G304 -- path comes from Detect
	if err != nil {
		return nil, cursor, fmt.Errorf("read opencode message: %w", err)
	}
	size := int64(len(b))
	if cursor.Offset == size {
		return nil, cursor, nil
	}
	var f fileMessage
	if err := json.Unmarshal(b, &f); err != nil {
		slog.Debug("skip opencode message file", "reason", err.Error())
		return nil, sources.Cursor{Offset: size}, nil
	}
	m := message{
		ID: f.ID, SessionID: f.SessionID, Role: f.Role, ModelID: f.ModelID, ProviderID: f.ProviderID,
		Created: int64(f.Time.Created), Tokens: f.Tokens, Dir: f.Path.Cwd,
	}
	var out []event.UsageEvent
	if e, ok := s.event(m); ok {
		out = append(out, e)
	}
	return out, sources.Cursor{Offset: size}, nil
}

func (s *Source) event(m message) (event.UsageEvent, bool) {
	if m.Role != "assistant" || m.Tokens == nil || m.ID == "" || m.SessionID == "" || m.Created <= 0 {
		return event.UsageEvent{}, false
	}
	t := m.Tokens
	tok := event.Tokens{
		Input:      max(t.Input, 0),
		Output:     t.output(),
		CacheRead:  max(t.Cache.Read, 0),
		CacheWrite: max(t.Cache.Write, 0),
		Reasoning:  max(t.Reasoning, 0), // part of Output
	}
	if tok == (event.Tokens{}) {
		return event.UsageEvent{}, false // still streaming, or failed before any usage
	}
	model := strings.ToLower(strings.TrimSpace(m.ModelID))
	e := event.UsageEvent{
		EventID:          event.LocalID(event.SourceOpenCodeLocal, m.SessionID, m.ID),
		Source:           event.SourceOpenCodeLocal,
		Tool:             event.ToolOpenCode,
		Origin:           event.OriginLocal,
		Granularity:      event.GranularityTurn,
		OccurredAt:       time.UnixMilli(m.Created).UTC(),
		SessionID:        m.SessionID,
		Repo:             s.repo(m.Dir),
		Model:            model,
		Provider:         provider(m.ProviderID, model),
		Tokens:           tok,
		Requests:         1,
		BillingMode:      event.BillingUnknown, // API key or plan login is not recorded per message
		CollectorVersion: s.CollectorVersion,
		SourceVersion:    m.Version,
	}
	if err := e.Validate(); err != nil {
		slog.Debug("skip opencode message", "reason", err.Error())
		return event.UsageEvent{}, false
	}
	return e, true
}

// provider maps OpenCode's provider id. Gateways (OpenCode Zen, OpenRouter,
// Ollama and others) are attributed by model name where it is recognizable.
func provider(id, model string) event.Provider {
	switch id {
	case "anthropic", "amazon-bedrock-anthropic", "google-vertex-anthropic":
		return event.ProviderAnthropic
	case "openai", "azure":
		return event.ProviderOpenAI
	case "google", "google-vertex":
		return event.ProviderGoogle
	case "github-copilot":
		return event.ProviderGitHub
	}
	switch {
	case strings.HasPrefix(model, "claude"):
		return event.ProviderAnthropic
	case strings.HasPrefix(model, "gpt-"), strings.HasPrefix(model, "o3"), strings.HasPrefix(model, "o4"):
		return event.ProviderOpenAI
	case strings.HasPrefix(model, "gemini"):
		return event.ProviderGoogle
	}
	return event.ProviderOther
}

func (s *Source) repo(dir string) string {
	if s.Repo != nil {
		return s.Repo(dir)
	}
	s.mu.Lock()
	if s.resolver == nil {
		s.resolver = repo.NewResolver().Resolve
	}
	r := s.resolver
	s.mu.Unlock()
	return r(dir)
}

// Dedupe drops repeated events, keeping the first. Older message files are
// copied into the database by newer versions, so the same message can be
// found in both; it has the same session and message id in each.
func (s *Source) Dedupe(events []event.UsageEvent) []event.UsageEvent {
	seen := make(map[string]bool, len(events))
	out := events[:0:0]
	for _, e := range events {
		if !seen[e.EventID] {
			seen[e.EventID] = true
			out = append(out, e)
		}
	}
	return out
}
