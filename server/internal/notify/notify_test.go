package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/smtp"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// memStore is an in-memory channel store.
type memStore struct{ channels map[string]store.Channel }

func (m *memStore) ListChannels(context.Context) ([]store.Channel, error) {
	var out []store.Channel
	for _, c := range m.channels {
		out = append(out, c)
	}
	return out, nil
}
func (m *memStore) GetChannel(_ context.Context, id string) (store.Channel, error) {
	c, ok := m.channels[id]
	if !ok {
		return store.Channel{}, store.ErrNotFound
	}
	return c, nil
}
func (m *memStore) CreateChannel(_ context.Context, _, kind, name string, config []byte, hint string) (store.Channel, error) {
	c := store.Channel{ID: "ch" + string(rune('0'+len(m.channels))), Kind: kind, Name: name, Config: config, Hint: hint, CreatedAt: time.Now()}
	m.channels[c.ID] = c
	return c, nil
}
func (m *memStore) UpdateChannel(_ context.Context, _, id string, name *string, config []byte, hint string) (store.Channel, error) {
	c, ok := m.channels[id]
	if !ok {
		return store.Channel{}, store.ErrNotFound
	}
	if name != nil {
		c.Name = *name
	}
	if config != nil {
		c.Config, c.Hint = config, hint
	}
	m.channels[id] = c
	return c, nil
}
func (m *memStore) DeleteChannel(_ context.Context, _, id string) error {
	delete(m.channels, id)
	return nil
}

func service(t *testing.T, smtpAddr string) (*Service, *memStore) {
	t.Helper()
	box, err := auth.NewBox("0123456789abcdef0123456789abcdef")
	if err != nil {
		t.Fatal(err)
	}
	m := &memStore{channels: map[string]store.Channel{}}
	return &Service{Store: m, Box: box, SMTP: SMTP{Addr: smtpAddr, From: "alerts@example.com"}}, m
}

func TestValidate(t *testing.T) {
	s, _ := service(t, "")
	withSMTP, _ := service(t, "smtp.example.com:587")
	cases := []struct {
		name  string
		s     *Service
		kind  string
		title string
		t     Target
		want  string // "" valid; a field name; or "smtp"
	}{
		{"slack", s, KindSlack, "Leads", Target{URL: "https://hooks.slack.com/services/T0/B0/xyz"}, ""},
		{"slack over http", s, KindSlack, "Leads", Target{URL: "http://hooks.slack.com/services/T0/B0/xyz"}, "url"},
		{"slack elsewhere", s, KindSlack, "Leads", Target{URL: "https://evil.example/services/x"}, "url"},
		{"webhook", s, KindWebhook, "Ops", Target{URL: "https://ops.example.com/hook", Secret: "s3"}, ""},
		{"webhook on localhost", s, KindWebhook, "Dev", Target{URL: "http://127.0.0.1:9000/hook"}, ""},
		{"webhook over http", s, KindWebhook, "Ops", Target{URL: "http://ops.example.com/hook"}, "url"},
		{"email without smtp", s, KindEmail, "Leads", Target{To: "a@example.com"}, "smtp"},
		{"email", withSMTP, KindEmail, "Leads", Target{To: "a@example.com, Bob <b@example.com>"}, ""},
		{"bad recipients", withSMTP, KindEmail, "Leads", Target{To: "not an address"}, "to"},
		{"no name", s, KindSlack, "  ", Target{URL: "https://hooks.slack.com/services/x"}, "name"},
		{"unknown kind", s, "sms", "x", Target{}, "kind"},
	}
	for _, tc := range cases {
		err := tc.s.Validate(tc.kind, tc.title, tc.t)
		var fe *FieldError
		got := ""
		switch {
		case errors.Is(err, ErrNoSMTP):
			got = "smtp"
		case errors.As(err, &fe):
			got = fe.Field
		case err != nil:
			got = err.Error()
		}
		if got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestCreateSealsTheTarget(t *testing.T) {
	s, m := service(t, "")
	c, err := s.Create(context.Background(), "", KindWebhook, " Ops ", Target{URL: "https://ops.example.com/hooks/secret-path-1234", Secret: "sign-me"})
	if err != nil {
		t.Fatal(err)
	}
	stored := m.channels[c.ID]
	if bytes.Contains(stored.Config, []byte("secret-path")) || bytes.Contains(stored.Config, []byte("sign-me")) {
		t.Error("target stored in plain text")
	}
	if c.Name != "Ops" || c.Hint != "ops.example.com…1234" {
		t.Errorf("channel %+v", c)
	}
	noKey := &Service{Store: m}
	if _, err := noKey.Create(context.Background(), "", KindWebhook, "x", Target{URL: "https://a.example"}); !errors.Is(err, ErrNoSecretKey) {
		t.Errorf("without the secret key: %v", err)
	}
}

// receiver records what a webhook or Slack receives.
type receiver struct {
	body   []byte
	header http.Header
	status int
}

func (r *receiver) server(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.body, _ = io.ReadAll(req.Body)
		r.header = req.Header
		if r.status != 0 {
			w.WriteHeader(r.status)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func seal(t *testing.T, s *Service, m *memStore, kind string, target Target) string {
	t.Helper()
	plain, _ := json.Marshal(target)
	c, _ := m.CreateChannel(context.Background(), "", kind, "x", s.Box.Seal(plain, label(kind)), "")
	return c.ID
}

func TestSend(t *testing.T) {
	ctx := context.Background()
	s, m := service(t, "smtp.example.com:587")
	msg := Message{Event: "budget_threshold", Title: "Platform reached 80% of its monthly budget", Text: "$400.00 of $500.00 spent.", Link: "https://tk.example/", Data: map[string]any{"threshold": 80}}

	// Slack: text with the title in bold and a link
	slack := &receiver{}
	srv := slack.server(t)
	s.Client = srv.Client()
	if err := s.Send(ctx, seal(t, s, m, KindSlack, Target{URL: srv.URL + "/services/T0/B0/x"}), msg); err != nil {
		t.Fatal(err)
	}
	var sb map[string]string
	_ = json.Unmarshal(slack.body, &sb)
	if sb["text"] != "*Platform reached 80% of its monthly budget*\n$400.00 of $500.00 spent.\n<https://tk.example/|Open Tokenkitty>" {
		t.Errorf("slack body %q", slack.body)
	}

	// webhook: signed JSON the receiver can verify
	hook := &receiver{}
	hsrv := hook.server(t)
	if err := s.Send(ctx, seal(t, s, m, KindWebhook, Target{URL: hsrv.URL + "/hook", Secret: "sign-me"}), msg); err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha256.New, []byte("sign-me"))
	mac.Write(hook.body)
	if hook.header.Get("X-Tokenkitty-Signature") != "sha256="+hex.EncodeToString(mac.Sum(nil)) {
		t.Error("signature does not verify")
	}
	var wb map[string]any
	_ = json.Unmarshal(hook.body, &wb)
	if wb["event"] != "budget_threshold" || wb["data"].(map[string]any)["threshold"] != 80.0 {
		t.Errorf("webhook body %s", hook.body)
	}

	// a failing receiver: the error names the status, never the secret URL
	bad := &receiver{status: http.StatusGone}
	bsrv := bad.server(t)
	err := s.Send(ctx, seal(t, s, m, KindWebhook, Target{URL: bsrv.URL + "/hooks/secret-path"}), msg)
	if err == nil || err.Error() != "x: the receiver answered 410" || strings.Contains(err.Error(), "secret-path") {
		t.Errorf("failing receiver: %v", err)
	}

	// email
	var sent struct {
		addr, from string
		to         []string
		msg        string
	}
	s.SendMail = func(addr string, _ smtp.Auth, from string, to []string, m []byte) error {
		sent.addr, sent.from, sent.to, sent.msg = addr, from, to, string(m)
		return nil
	}
	if err := s.Send(ctx, seal(t, s, m, KindEmail, Target{To: "lead@example.com, Bob <bob@example.com>"}), msg); err != nil {
		t.Fatal(err)
	}
	if sent.addr != "smtp.example.com:587" || len(sent.to) != 2 || sent.to[1] != "bob@example.com" ||
		!strings.Contains(sent.msg, "Subject: Platform reached 80% of its monthly budget\r\n") || !strings.Contains(sent.msg, "https://tk.example/") {
		t.Errorf("email %+v", sent)
	}

	if err := s.Send(ctx, "nope", msg); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown channel: %v", err)
	}
}

func TestUpdate(t *testing.T) {
	ctx := context.Background()
	s, _ := service(t, "")
	c, _ := s.Create(ctx, "", KindSlack, "Leads", Target{URL: "https://hooks.slack.com/services/T0/B0/aaaa"})
	name := " Engineering leads "
	got, err := s.Update(ctx, "", c.ID, &name, nil)
	if err != nil || got.Name != "Engineering leads" || got.Hint != c.Hint {
		t.Errorf("rename %+v %v", got, err)
	}
	got, err = s.Update(ctx, "", c.ID, nil, &Target{URL: "https://hooks.slack.com/services/T0/B0/bbbb"})
	if err != nil || got.Hint != "hooks.slack.com…bbbb" {
		t.Errorf("new target %+v %v", got, err)
	}
	if _, err := s.Update(ctx, "", c.ID, nil, &Target{URL: "https://evil.example/x"}); err == nil {
		t.Error("bad target accepted")
	}
	empty := ""
	if _, err := s.Update(ctx, "", c.ID, &empty, nil); err == nil {
		t.Error("empty name accepted")
	}
}
