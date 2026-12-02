// Package codex reads OpenAI Codex usage from its local session logs.
//
// Format verified on Codex 0.115 to 0.169 (VS Code extension; see README.md).
// Sessions are JSONL rollout files, older ones compressed as .jsonl.zst. Only
// the allow-listed fields of record below are decoded.
package codex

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
	"time"

	"github.com/klauspost/compress/zstd"

	"github.com/tokenkitty/tokenkitty/collector/repo"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

// Source reads Codex session logs.
type Source struct {
	// CollectorVersion is stamped on every event.
	CollectorVersion string
	// Repo maps a session's working directory to a repo identifier.
	// If nil, the git remote is resolved with repo.NewResolver.
	Repo func(cwd string) string
}

var _ sources.Source = (*Source)(nil)

// Name returns the event source.
func (s *Source) Name() event.Source { return event.SourceCodexLocal }

// Detect returns every session log: for each entry of CODEX_HOME
// (comma-separated, default ~/.codex), the files under its sessions folder,
// or, for a folder without one, the files directly in it.
func (s *Source) Detect(env sources.Env) ([]string, error) {
	var roots []string
	if v := env.Getenv("CODEX_HOME"); v != "" {
		for _, d := range strings.Split(v, ",") {
			if d = strings.TrimSpace(d); d != "" {
				roots = append(roots, d)
			}
		}
	} else {
		roots = []string{filepath.Join(env.Home, ".codex")}
	}

	var files []string
	for _, root := range roots {
		dir := root
		if info, err := os.Stat(filepath.Join(root, "sessions")); err == nil && info.IsDir() {
			dir = filepath.Join(root, "sessions")
		}
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				if errors.Is(err, fs.ErrNotExist) {
					return nil
				}
				return err
			}
			if !d.IsDir() && (strings.HasSuffix(d.Name(), ".jsonl") || strings.HasSuffix(d.Name(), ".jsonl.zst")) {
				files = append(files, path)
			}
			return nil
		})
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", dir, err)
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// usage is a token count block as Codex writes it. cached_input_tokens is part
// of input_tokens, and reasoning_output_tokens is part of output_tokens.
type usage struct {
	Input      int64 `json:"input_tokens"`
	Cached     int64 `json:"cached_input_tokens"`
	CacheWrite int64 `json:"cache_write_input_tokens"`
	Output     int64 `json:"output_tokens"`
	Reasoning  int64 `json:"reasoning_output_tokens"`
}

// record holds the only fields ever decoded from a log line. Content fields
// (messages, reasoning, tool calls and output, instructions, world_state,
// permission paths, account ids) are not in this struct.
type record struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Payload   struct {
		Type       string `json:"type"`
		ID         string `json:"id"`  // session_meta: the session id
		Cwd        string `json:"cwd"` // session_meta, turn_context: used only to resolve the repo
		CLIVersion string `json:"cli_version"`
		Model      string `json:"model"` // turn_context
		SessionID  string `json:"session_id"`
		ResponseID string `json:"response_id"`
		Usage      *usage `json:"usage"` // token_usage_record: one model response
		Info       *struct {
			Total *usage `json:"total_token_usage"` // token_count: running total for the session
		} `json:"info"`
		RateLimits *struct {
			PlanType *string `json:"plan_type"`
		} `json:"rate_limits"`
	} `json:"payload"`
}

// interesting is a cheap filter: only lines with one of these markers can matter.
var interesting = [][]byte{[]byte(`"session_meta"`), []byte(`"turn_context"`), []byte(`"token_count"`), []byte(`"token_usage_record"`)}

// Read returns the events in path after cursor.
//
// A plain .jsonl file is parsed from the start each time, because a usage line
// needs the model and running total from earlier lines, but only events from
// lines after the cursor are returned. A .jsonl.zst file is an archive that does
// not change: it is read once, and the cursor stores its size.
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

	var (
		r       io.Reader = f
		emitAt  int64     // emit events from lines starting at or after this offset
		archive = strings.HasSuffix(path, ".zst")
	)
	if archive {
		if cursor.Offset == info.Size() {
			return nil, cursor, nil
		}
		zr, err := zstd.NewReader(f)
		if err != nil {
			return nil, cursor, fmt.Errorf("open compressed session log: %w", err)
		}
		defer zr.Close()
		r = zr
	} else if cursor.Offset <= info.Size() {
		emitAt = cursor.Offset
	}

	lines, end, err := readLines(ctx, r)
	if err != nil {
		return nil, cursor, err
	}
	events := s.parse(lines, emitAt, path)
	if archive {
		return events, sources.Cursor{Offset: info.Size()}, nil
	}
	return events, sources.Cursor{Offset: end}, nil
}

type line struct {
	start int64
	rec   record
}

// readLines decodes every complete line that may carry usage context. end is
// the offset just past the last complete line.
func readLines(ctx context.Context, r io.Reader) (lines []line, end int64, err error) {
	br := bufio.NewReaderSize(r, 256*1024)
	for n := 0; ; n++ {
		if n%1000 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, 0, err
			}
		}
		b, err := br.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			return lines, end, nil // an incomplete last line waits for the next read
		}
		if err != nil {
			return nil, 0, fmt.Errorf("read session log: %w", err)
		}
		start := end
		end += int64(len(b))
		if !slices.ContainsFunc(interesting, func(m []byte) bool { return bytes.Contains(b, m) }) {
			continue
		}
		var rec record
		if json.Unmarshal(b, &rec) == nil {
			lines = append(lines, line{start: start, rec: rec})
		}
	}
}

// parse turns decoded lines into events, returning those that start at or after emitAt.
func (s *Source) parse(lines []line, emitAt int64, path string) []event.UsageEvent {
	resolve := s.Repo
	if resolve == nil {
		resolve = repo.NewResolver().Resolve
	}

	// Newer Codex writes one token_usage_record per model response, always
	// before the matching token_count. When a file has them, they are the
	// source: they also include calls the running total leaves out. Older
	// versions only write token_count running totals.
	hasRecords, plan := false, ""
	for _, l := range lines {
		switch {
		case l.rec.Type == "token_usage_record":
			hasRecords = true
		case l.rec.Payload.Type == "token_count" && l.rec.Payload.RateLimits != nil && l.rec.Payload.RateLimits.PlanType != nil:
			plan = *l.rec.Payload.RateLimits.PlanType
		}
	}
	billing, planName := planBilling(plan)

	var (
		out             []event.UsageEvent
		session, ver    string
		model, cwd      string
		prev            usage
		sessionFromName = sessionFromPath(path)
	)
	for _, l := range lines {
		rec, p := l.rec, l.rec.Payload
		var (
			u      usage
			turnID string
		)
		switch {
		case rec.Type == "session_meta":
			session, ver = p.ID, p.CLIVersion
			if p.Cwd != "" {
				cwd = p.Cwd
			}
			continue
		case rec.Type == "turn_context":
			model = p.Model
			if p.Cwd != "" {
				cwd = p.Cwd
			}
			continue
		case rec.Type == "token_usage_record" && p.Usage != nil:
			u, turnID = *p.Usage, p.ResponseID
			if p.SessionID != "" {
				session = p.SessionID
			}
		case !hasRecords && rec.Type == "event_msg" && p.Type == "token_count" && p.Info != nil && p.Info.Total != nil:
			total := *p.Info.Total
			if total == prev {
				continue // Codex repeats a running total when nothing new happened
			}
			u = usage{
				Input:      total.Input - prev.Input,
				Cached:     total.Cached - prev.Cached,
				CacheWrite: total.CacheWrite - prev.CacheWrite,
				Output:     total.Output - prev.Output,
				Reasoning:  total.Reasoning - prev.Reasoning,
			}
			turnID = fmt.Sprintf("total:%d:%d:%d:%d:%d", total.Input, total.Cached, total.CacheWrite, total.Output, total.Reasoning)
			prev = total
		default:
			continue
		}
		if l.start < emitAt || u == (usage{}) {
			continue
		}
		if session == "" {
			session = sessionFromName
		}
		at, err := time.Parse(time.RFC3339Nano, rec.Timestamp)
		if err != nil {
			continue
		}
		e := event.UsageEvent{
			EventID:     event.LocalID(event.SourceCodexLocal, session, turnID),
			Source:      event.SourceCodexLocal,
			Tool:        event.ToolCodex,
			Origin:      event.OriginLocal,
			Granularity: event.GranularityTurn,
			OccurredAt:  at.UTC(),
			SessionID:   session,
			Repo:        resolve(cwd),
			Model:       strings.ToLower(model),
			Provider:    event.ProviderOpenAI,
			Tokens: event.Tokens{
				Input:      max(u.Input-u.Cached, 0), // cached input is part of input_tokens
				CacheRead:  u.Cached,
				CacheWrite: u.CacheWrite,
				Output:     u.Output,
				Reasoning:  u.Reasoning, // part of output_tokens
			},
			Requests:         1,
			BillingMode:      billing,
			Plan:             planName,
			CollectorVersion: s.CollectorVersion,
			SourceVersion:    ver,
		}
		if err := e.Validate(); err != nil {
			slog.Debug("skip codex record", "reason", err.Error())
			continue
		}
		out = append(out, e)
	}
	return out
}

// sessionFromPath falls back to the rollout file name when a log has no session_meta.
func sessionFromPath(path string) string {
	base := filepath.Base(path)
	base = strings.TrimSuffix(strings.TrimSuffix(base, ".zst"), ".jsonl")
	return strings.TrimPrefix(base, "rollout-")
}

// Dedupe drops repeated events, keeping the first. Codex does not copy usage
// between session files, so repeats only come from reading a file twice.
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

// planBilling turns Codex's plan_type (the ChatGPT plan it was signed in
// with) into a billing mode and plan name. No plan means an API key or an
// unknown login. Workspace plans are seats; personal plans, the free plan
// included, are subscriptions (D43).
func planBilling(planType string) (event.BillingMode, string) {
	p := strings.ToLower(strings.TrimSpace(planType))
	if p == "" {
		return event.BillingUnknown, ""
	}
	mode := event.BillingSubscription
	switch p {
	case "team", "business", "enterprise", "edu":
		mode = event.BillingSeat
	}
	name := "chatgpt_" + p
	if event.CheckPlan(name) != nil {
		name = ""
	}
	return mode, name
}
