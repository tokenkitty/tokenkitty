// Package claudecode reads Claude Code usage from its local session logs.
//
// Format verified on Claude Code 2.1.247 (see README.md). Only assistant
// records are read, and only through the allow-listed fields of record below.
package claudecode

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/tokenkitty/tokenkitty/collector/repo"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// syntheticModel marks records Claude Code writes itself, such as API errors.
const syntheticModel = "<synthetic>"

// Source reads Claude Code session logs.
type Source struct {
	// CollectorVersion is stamped on every event.
	CollectorVersion string
	// Repo maps a session's working directory to a repo identifier.
	// If nil, the git remote is resolved with repo.NewResolver.
	Repo func(cwd string) string

	mu       sync.Mutex
	billings map[string]billing // by data directory, refreshed by Detect
}

var _ sources.Source = (*Source)(nil)

// Name returns the event source.
func (s *Source) Name() event.Source { return event.SourceClaudeCodeLocal }

// Detect returns every session log under the Claude Code data directories:
// each entry of CLAUDE_CONFIG_DIR (comma-separated) if set, otherwise
// ~/.claude and ~/.config/claude. Missing directories are skipped.
func (s *Source) Detect(env sources.Env) ([]string, error) {
	var roots []string
	if v := env.Getenv("CLAUDE_CONFIG_DIR"); v != "" {
		for _, d := range strings.Split(v, ",") {
			if d = strings.TrimSpace(d); d != "" {
				roots = append(roots, d)
			}
		}
	} else {
		roots = []string{filepath.Join(env.Home, ".claude"), filepath.Join(env.Home, ".config", "claude")}
	}

	// how the account pays: .claude.json inside CLAUDE_CONFIG_DIR, otherwise in the home directory
	billings := make(map[string]billing, len(roots))
	for _, root := range roots {
		account := filepath.Join(env.Home, ".claude.json")
		if env.Getenv("CLAUDE_CONFIG_DIR") != "" {
			account = filepath.Join(root, ".claude.json")
		}
		billings[filepath.Clean(root)] = readBilling(account)
	}
	s.mu.Lock()
	s.billings = billings
	s.mu.Unlock()

	var files []string
	for _, root := range roots {
		projects := filepath.Join(root, "projects")
		err := filepath.WalkDir(projects, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if !d.IsDir() && strings.HasSuffix(d.Name(), ".jsonl") {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", projects, err)
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// record holds the only fields ever decoded from a log line. Content fields
// (message.content, toolUseResult, titles, prompts) are not in this struct,
// so they are skipped by the decoder and never stored.
type record struct {
	Type      string `json:"type"`
	Timestamp string `json:"timestamp"`
	SessionID string `json:"sessionId"`
	RequestID string `json:"requestId"`
	Version   string `json:"version"`
	Cwd       string `json:"cwd"` // used only to resolve the repo; never sent
	Message   struct {
		ID    string `json:"id"`
		Model string `json:"model"`
		Usage *struct {
			InputTokens         int64 `json:"input_tokens"`
			OutputTokens        int64 `json:"output_tokens"`
			CacheCreationTokens int64 `json:"cache_creation_input_tokens"`
			CacheReadTokens     int64 `json:"cache_read_input_tokens"`
			CacheCreation       *struct {
				OneHourTokens int64 `json:"ephemeral_1h_input_tokens"`
			} `json:"cache_creation"`
			OutputTokensDetails *struct {
				ThinkingTokens int64 `json:"thinking_tokens"`
			} `json:"output_tokens_details"`
		} `json:"usage"`
	} `json:"message"`
}

// Read returns the usage events in path after cursor. It reads only complete
// lines, so a line still being written is picked up on the next read.
func (s *Source) Read(ctx context.Context, path string, cursor sources.Cursor) ([]event.UsageEvent, sources.Cursor, error) {
	f, err := os.Open(path) // #nosec G304 -- path comes from Detect
	if err != nil {
		return nil, cursor, fmt.Errorf("open session log: %w", err)
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, cursor, fmt.Errorf("stat session log: %w", err)
	}
	if info.Size() < cursor.Offset {
		cursor.Offset = 0 // the file was truncated or replaced
	}
	if _, err := f.Seek(cursor.Offset, io.SeekStart); err != nil {
		return nil, cursor, fmt.Errorf("seek session log: %w", err)
	}

	resolve := s.Repo
	if resolve == nil {
		resolve = repo.NewResolver().Resolve
	}
	bill := s.billingFor(path)

	var events []event.UsageEvent
	r := bufio.NewReaderSize(f, 64*1024)
	for n := 0; ; n++ {
		if n%1000 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, cursor, err
			}
		}
		line, err := r.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break // an incomplete last line waits for the next read
		}
		if err != nil {
			return nil, cursor, fmt.Errorf("read session log: %w", err)
		}
		cursor.Offset += int64(len(line))

		if e, ok := s.parse(line, resolve); ok {
			bill.apply(&e)
			events = append(events, e)
		}
	}
	return Dedupe(events), cursor, nil
}

// billingFor returns the billing of the data directory that holds path.
func (s *Source) billingFor(path string) billing {
	s.mu.Lock()
	defer s.mu.Unlock()
	best, found := "", billing{}
	for root, b := range s.billings {
		if strings.HasPrefix(path, root+string(filepath.Separator)) && len(root) > len(best) {
			best, found = root, b
		}
	}
	return found
}

// parse turns one log line into an event. ok is false for lines that carry no usage.
func (s *Source) parse(line []byte, resolve func(string) string) (event.UsageEvent, bool) {
	if !bytes.Contains(line, []byte(`"assistant"`)) {
		return event.UsageEvent{}, false
	}
	var rec record
	if err := json.Unmarshal(line, &rec); err != nil {
		return event.UsageEvent{}, false
	}
	m := rec.Message
	if rec.Type != "assistant" || m.ID == "" || m.Usage == nil || m.Model == syntheticModel {
		return event.UsageEvent{}, false
	}
	at, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
	if err != nil {
		return event.UsageEvent{}, false
	}

	e := event.UsageEvent{
		EventID:     event.LocalID(event.SourceClaudeCodeLocal, m.ID, rec.RequestID),
		Source:      event.SourceClaudeCodeLocal,
		Tool:        event.ToolClaudeCode,
		Origin:      event.OriginLocal,
		Granularity: event.GranularityTurn,
		OccurredAt:  at.UTC(),
		SessionID:   rec.SessionID,
		Repo:        resolve(rec.Cwd),
		Model:       strings.ToLower(m.Model),
		Provider:    event.ProviderAnthropic,
		Tokens: event.Tokens{
			Input:      m.Usage.InputTokens,
			Output:     m.Usage.OutputTokens,
			CacheRead:  m.Usage.CacheReadTokens,
			CacheWrite: m.Usage.CacheCreationTokens,
		},
		Requests:         1,
		BillingMode:      event.BillingUnknown,
		CollectorVersion: s.CollectorVersion,
		SourceVersion:    rec.Version,
	}
	if d := m.Usage.OutputTokensDetails; d != nil {
		e.Tokens.Reasoning = d.ThinkingTokens // already included in Output
	}
	if c := m.Usage.CacheCreation; c != nil {
		// part of CacheWrite; capped because one record in testing had a 1h
		// count above a total of zero
		e.Tokens.CacheWrite1h = min(c.OneHourTokens, e.Tokens.CacheWrite)
	}
	if err := e.Validate(); err != nil {
		slog.Debug("skip claude code record", "reason", err.Error())
		return event.UsageEvent{}, false
	}
	return e, true
}

// Dedupe merges events that share an event_id; see the package-level Dedupe.
func (s *Source) Dedupe(events []event.UsageEvent) []event.UsageEvent { return Dedupe(events) }

// Dedupe merges events that share an event_id, keeping first-seen order.
//
// Claude Code writes one line per content block of a response, and a forked
// or resumed session copies earlier messages into a new file. Merged events
// take the token counts of the copy with the most output tokens (the most
// complete one; later copies win ties) and the time, session and repo of the
// earliest copy (the original).
func Dedupe(events []event.UsageEvent) []event.UsageEvent {
	index := make(map[string]int, len(events))
	out := events[:0:0]
	for _, e := range events {
		i, seen := index[e.EventID]
		if !seen {
			index[e.EventID] = len(out)
			out = append(out, e)
			continue
		}
		out[i] = merge(out[i], e)
	}
	return out
}

func merge(a, b event.UsageEvent) event.UsageEvent {
	counts := a
	if b.Tokens.Output >= a.Tokens.Output {
		counts = b
	}
	merged := a
	if b.OccurredAt.Before(a.OccurredAt) {
		merged = b
	}
	merged.Tokens = counts.Tokens
	return merged
}
