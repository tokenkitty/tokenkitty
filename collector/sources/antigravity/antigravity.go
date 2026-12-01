// Package antigravity reads Google Antigravity usage from the running app.
//
// Antigravity encrypts its saved conversations, so they cannot be parsed from
// disk. While the app runs, its local language server answers RPC calls on
// 127.0.0.1 and returns per-call token usage for any saved conversation. The
// port and CSRF token come from the daemon files the app writes. Format
// verified on Antigravity IDE (December 2026) on Windows 11; see README.md.
package antigravity

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, no CGO

	"github.com/tokenkitty/tokenkitty/collector/repo"
	"github.com/tokenkitty/tokenkitty/collector/sources"
	"github.com/tokenkitty/tokenkitty/pkg/event"
)

const service = "exa.language_server_pb.LanguageServerService"

// dataDirs are the app data folders under ~/.gemini that hold conversations
// and daemon files. The IDE folder's conversations are a copy of the main one.
var dataDirs = []string{"antigravity", "antigravity-ide"}

// Source reads Antigravity usage through the running app.
type Source struct {
	// CollectorVersion is stamped on every event.
	CollectorVersion string
	// Repo maps a workspace folder to a repo identifier.
	// If nil, the git remote is resolved with repo.NewResolver.
	Repo func(dir string) string
	// HTTP is the client for the local RPC. If nil, a client with a timeout is used.
	HTTP *http.Client

	mu         sync.Mutex
	live       *endpoint // the last endpoint that answered
	resolver   func(string) string
	notRunning sync.Once
}

var _ sources.Source = (*Source)(nil)

// Name returns the event source.
func (s *Source) Name() event.Source { return event.SourceAntigravityLocal }

// Detect returns one file per saved conversation (conversations/<id>.pb).
// The file is only used to find the conversation id and to notice changes;
// its content is encrypted and never read.
func (s *Source) Detect(env sources.Env) ([]string, error) {
	var files []string
	seen := map[string]bool{}
	for _, d := range dataDirs {
		dir := filepath.Join(env.Home, ".gemini", d, "conversations")
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("scan %s: %w", dir, err)
		}
		for _, e := range entries {
			id, ok := strings.CutSuffix(e.Name(), ".pb")
			if e.IsDir() || !ok || seen[id] {
				continue
			}
			seen[id] = true
			files = append(files, filepath.Join(dir, e.Name()))
		}
	}
	slices.Sort(files)
	return files, nil
}

// Read returns every billed model call in the conversation at path.
//
// The cursor stores the conversation file's size. An unchanged file is
// skipped; a changed one is fetched again in full, and its events keep their
// event_id, so the server's upsert ignores the calls it already has. If the
// app is not running, Read returns no events and keeps the cursor, so the
// conversation is read on a later scan.
func (s *Source) Read(ctx context.Context, path string, cursor sources.Cursor) ([]event.UsageEvent, sources.Cursor, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, cursor, fmt.Errorf("stat conversation: %w", err)
	}
	if cursor.Offset == info.Size() {
		return nil, cursor, nil
	}
	gemini := filepath.Dir(filepath.Dir(filepath.Dir(path))) // ~/.gemini
	id := strings.TrimSuffix(filepath.Base(path), ".pb")

	body, err := s.fetch(ctx, gemini, id)
	if errors.Is(err, errNotRunning) {
		s.notRunning.Do(func() {
			slog.Info("antigravity is not running; its usage is read while the app is open")
		})
		return nil, cursor, nil
	}
	if err != nil {
		return nil, cursor, err
	}
	var resp metadataResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, cursor, fmt.Errorf("decode antigravity usage: %w", err)
	}
	workspace := s.workspace(ctx, filepath.Join(filepath.Dir(filepath.Dir(path)), "conversation_summaries.db"), id)
	return s.events(id, workspace, resp), sources.Cursor{Offset: info.Size()}, nil
}

// usage is one model call's token counts. Antigravity writes int64 values as
// JSON strings. inputTokens excludes cache reads, and outputTokens includes
// thinkingOutputTokens.
type usage struct {
	Model       string  `json:"model"`
	APIProvider string  `json:"apiProvider"`
	ResponseID  string  `json:"responseId"`
	MessageID   string  `json:"messageId"`
	Input       count64 `json:"inputTokens"`
	Output      count64 `json:"outputTokens"`
	CacheRead   count64 `json:"cacheReadTokens"`
	CacheWrite  count64 `json:"cacheWriteTokens"`
	Thinking    count64 `json:"thinkingOutputTokens"`
}

func (u *usage) empty() bool {
	return u == nil || u.Input == 0 && u.Output == 0 && u.CacheRead == 0 && u.CacheWrite == 0
}

// metadataResponse holds the only fields decoded from the RPC response. The
// system prompt, prompt sections, tool definitions and planner config are not
// in this struct, so they are never kept.
type metadataResponse struct {
	GeneratorMetadata []struct {
		StepIndices []int `json:"stepIndices"`
		ChatModel   *struct {
			ResponseModel     string `json:"responseModel"`
			Usage             *usage `json:"usage"`
			ChatStartMetadata struct {
				CreatedAt string `json:"createdAt"`
			} `json:"chatStartMetadata"`
			RetryInfos []struct {
				Usage *usage `json:"usage"`
			} `json:"retryInfos"`
		} `json:"chatModel"`
	} `json:"generatorMetadata"`
}

// count64 accepts a token count written as a JSON number or string.
type count64 int64

func (c *count64) UnmarshalJSON(b []byte) error {
	b = bytes.Trim(b, `"`)
	if len(b) == 0 || string(b) == "null" {
		*c = 0
		return nil
	}
	n, err := strconv.ParseInt(string(b), 10, 64)
	if err != nil {
		return fmt.Errorf("token count: %w", err)
	}
	*c = count64(max(n, 0))
	return nil
}

func (s *Source) events(session, workspace string, resp metadataResponse) []event.UsageEvent {
	var out []event.UsageEvent
	for _, g := range resp.GeneratorMetadata {
		cm := g.ChatModel
		if cm == nil {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, cm.ChatStartMetadata.CreatedAt)
		if err != nil {
			continue
		}
		step := -1
		if len(g.StepIndices) > 0 {
			step = g.StepIndices[0]
		}
		// Each retry that returned usage is a separate billed call with its
		// own responseId; the top-level usage is then their sum (or the last
		// one) and is not counted again. Without retry usage, the top level
		// is the call.
		type call struct {
			u    *usage
			turn string
		}
		var calls []call
		for i, r := range cm.RetryInfos {
			if !r.Usage.empty() {
				calls = append(calls, call{r.Usage, turnID(r.Usage, fmt.Sprintf("step:%d:retry:%d", step, i))})
			}
		}
		if len(calls) == 0 && !cm.Usage.empty() {
			calls = append(calls, call{cm.Usage, turnID(cm.Usage, fmt.Sprintf("step:%d", step))})
		}
		for _, c := range calls {
			model := modelName(cm.ResponseModel, c.u.Model)
			e := event.UsageEvent{
				EventID:     event.LocalID(event.SourceAntigravityLocal, session, c.turn),
				Source:      event.SourceAntigravityLocal,
				Tool:        event.ToolAntigravity,
				Origin:      event.OriginLocal,
				Granularity: event.GranularityTurn,
				OccurredAt:  at.UTC(),
				SessionID:   session,
				Repo:        s.repo(workspace),
				Model:       model,
				Provider:    provider(c.u.APIProvider, model),
				Tokens: event.Tokens{
					Input:      int64(c.u.Input),
					CacheRead:  int64(c.u.CacheRead),
					CacheWrite: int64(c.u.CacheWrite),
					Output:     int64(c.u.Output),
					Reasoning:  min(int64(c.u.Thinking), int64(c.u.Output)), // part of output
				},
				Requests:         1,
				BillingMode:      event.BillingSubscription, // a Google account plan, not an API key
				CollectorVersion: s.CollectorVersion,
			}
			if err := e.Validate(); err != nil {
				slog.Debug("skip antigravity call", "reason", err.Error())
				continue
			}
			out = append(out, e)
		}
	}
	return out
}

// turnID is the call's response id, else its message id, else its position in
// the conversation (steps are only ever appended, so the position is stable).
func turnID(u *usage, position string) string {
	switch {
	case u.ResponseID != "":
		return u.ResponseID
	case u.MessageID != "":
		return "message:" + u.MessageID
	default:
		return position
	}
}

// placeholders maps the model enums Antigravity reports when a call has no
// responseModel. Each enum appeared with exactly one responseModel in the
// verified data (13,000+ calls).
var placeholders = map[string]string{
	"MODEL_PLACEHOLDER_M15":   "gemini-3-flash-d",
	"MODEL_PLACEHOLDER_M16":   "gemini-pro-default",
	"MODEL_PLACEHOLDER_M18":   "gemini-3-flash",
	"MODEL_PLACEHOLDER_M20":   "gemini-3-flash-a",
	"MODEL_PLACEHOLDER_M26":   "claude-opus-4-6-thinking",
	"MODEL_PLACEHOLDER_M35":   "claude-sonnet-4-6",
	"MODEL_PLACEHOLDER_M37":   "gemini-3.1-pro-high",
	"MODEL_PLACEHOLDER_M47":   "gemini-3-flash-c",
	"MODEL_PLACEHOLDER_M84":   "gemini-default",
	"MODEL_PLACEHOLDER_M132":  "gemini-3-flash-a",
	"MODEL_PLACEHOLDER_M133":  "gemini-3-flash-b",
	"MODEL_PLACEHOLDER_M187":  "gemini-3-flash-d",
	"MODEL_CLAUDE_4_5_SONNET": "claude-sonnet-4-5",
}

// modelName prefers the model the API reported, then a known enum. An
// unknown enum is kept (lowercased) so the call still counts, without a price.
func modelName(responseModel, enum string) string {
	if m := strings.TrimSpace(responseModel); m != "" {
		return strings.ToLower(m)
	}
	if m := placeholders[enum]; m != "" {
		return m
	}
	return strings.ToLower(strings.TrimSpace(enum))
}

func provider(apiProvider, model string) event.Provider {
	switch {
	case strings.HasPrefix(apiProvider, "API_PROVIDER_GOOGLE"):
		return event.ProviderGoogle
	case strings.HasPrefix(apiProvider, "API_PROVIDER_ANTHROPIC"):
		return event.ProviderAnthropic
	case strings.HasPrefix(apiProvider, "API_PROVIDER_OPENAI"):
		return event.ProviderOpenAI
	case strings.HasPrefix(model, "gemini"):
		return event.ProviderGoogle
	case strings.HasPrefix(model, "claude"):
		return event.ProviderAnthropic
	case strings.HasPrefix(model, "gpt"):
		return event.ProviderOpenAI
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

// workspace returns the conversation's first workspace folder from the app's
// summary database, or "" if it is not known. Only conversation_id and
// workspace_uris are read; titles and previews are never selected.
func (s *Source) workspace(ctx context.Context, dbPath, id string) string {
	if _, err := os.Stat(dbPath); err != nil {
		return ""
	}
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(dbPath)+"?mode=ro&_pragma=busy_timeout(2000)")
	if err != nil {
		return ""
	}
	defer func() { _ = db.Close() }()
	var uris string
	err = db.QueryRowContext(ctx, `SELECT workspace_uris FROM conversation_summaries WHERE conversation_id = ?`, id).Scan(&uris)
	if err != nil {
		slog.Debug("antigravity workspace not found", "reason", err.Error())
		return ""
	}
	var list []string
	if json.Unmarshal([]byte(uris), &list) != nil || len(list) == 0 {
		return ""
	}
	return pathFromURI(list[0])
}

var drivePath = regexp.MustCompile(`^/[A-Za-z]:`)

// pathFromURI turns a file:// URI into a local path ("" for other schemes).
func pathFromURI(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return ""
	}
	p := u.Path
	if drivePath.MatchString(p) {
		p = p[1:] // file:///d:/x is d:/x
	}
	return filepath.FromSlash(p)
}

// endpoint is a running language server found through a daemon file.
type endpoint struct {
	port int
	csrf string
}

var errNotRunning = errors.New("antigravity is not running")

// fetch returns the generator metadata of one conversation.
func (s *Source) fetch(ctx context.Context, gemini, id string) ([]byte, error) {
	req, _ := json.Marshal(map[string]string{"cascadeId": id})
	s.mu.Lock()
	ep := s.live
	s.mu.Unlock()
	if ep == nil || !s.alive(ctx, ep) {
		ep = s.discover(ctx, gemini)
		if ep == nil {
			return nil, errNotRunning
		}
		s.mu.Lock()
		s.live = ep
		s.mu.Unlock()
	}
	body, status, err := s.call(ctx, ep, "GetCascadeTrajectoryGeneratorMetadata", req, 0)
	if err != nil {
		return nil, fmt.Errorf("antigravity rpc: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("antigravity rpc: status %d", status)
	}
	return body, nil
}

// discover tries every daemon file and returns the first server that answers.
// Files of exited processes stay on disk, so each is checked with a heartbeat.
func (s *Source) discover(ctx context.Context, gemini string) *endpoint {
	var files []string
	for _, d := range dataDirs {
		m, _ := filepath.Glob(filepath.Join(gemini, d, "daemon", "*.json"))
		files = append(files, m...)
	}
	// newest first: the live server usually wrote the latest file
	slices.SortFunc(files, func(a, b string) int { return modTime(b).Compare(modTime(a)) })
	for _, f := range files {
		b, err := os.ReadFile(f) // #nosec G304 -- daemon file under ~/.gemini
		if err != nil {
			continue
		}
		var d struct {
			HTTPPort  int    `json:"httpPort"`
			CSRFToken string `json:"csrfToken"`
		}
		if json.Unmarshal(b, &d) != nil || d.HTTPPort <= 0 || d.HTTPPort > 65535 || d.CSRFToken == "" {
			continue
		}
		ep := &endpoint{port: d.HTTPPort, csrf: d.CSRFToken}
		if s.alive(ctx, ep) {
			return ep
		}
	}
	return nil
}

func modTime(path string) time.Time {
	info, err := os.Stat(path)
	if err != nil {
		return time.Time{}
	}
	return info.ModTime()
}

func (s *Source) alive(ctx context.Context, ep *endpoint) bool {
	_, status, err := s.call(ctx, ep, "Heartbeat", []byte("{}"), 2*time.Second)
	return err == nil && status == http.StatusOK
}

// maxResponse bounds one conversation's metadata (the largest seen was ~25 MB).
const maxResponse = 512 << 20

func (s *Source) call(ctx context.Context, ep *endpoint, method string, body []byte, timeout time.Duration) ([]byte, int, error) {
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	u := fmt.Sprintf("http://127.0.0.1:%d/%s/%s", ep.port, service, method)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("X-Codeium-Csrf-Token", ep.csrf)
	client := s.HTTP
	if client == nil {
		client = &http.Client{Timeout: 5 * time.Minute}
	}
	resp, err := client.Do(req) // #nosec G704 -- loopback only
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse))
	if err != nil {
		return nil, 0, err
	}
	return b, resp.StatusCode, nil
}

// Dedupe drops repeated events, keeping the first. A conversation's calls are
// served once per conversation id, so repeats only come from reading it twice.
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
