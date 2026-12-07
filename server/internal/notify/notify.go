// Package notify sends alerts to Slack incoming webhooks, generic webhooks
// and email (M4.1, D56). Channel targets are sealed with TOKENKITTY_SECRET_KEY
// like integration credentials, and never returned by the API.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// Channel kinds.
const (
	KindSlack   = "slack"
	KindWebhook = "webhook"
	KindEmail   = "email"
)

// Target is a channel's sealed settings.
type Target struct {
	URL    string `json:"url,omitempty"`    // slack and webhook
	Secret string `json:"secret,omitempty"` // webhook: signs each request (HMAC-SHA256)
	To     string `json:"to,omitempty"`     // email: comma-separated recipients
}

// Message is one alert.
type Message struct {
	Event string         // budget_threshold, runaway_session or test
	Title string         // one line, e.g. "Platform reached 80% of its monthly budget"
	Text  string         // a few plain lines
	Link  string         // optional, to the dashboard
	Data  map[string]any // machine-readable details for webhooks
}

// SMTP sends email. Addr "" means email is not configured.
type SMTP struct {
	Addr     string // host:port, STARTTLS used when offered (port 587)
	User     string
	Password string
	From     string
}

// Store is what notify needs from storage.
type Store interface {
	ListChannels(ctx context.Context) ([]store.Channel, error)
	GetChannel(ctx context.Context, channelID string) (store.Channel, error)
	CreateChannel(ctx context.Context, by, kind, name string, config []byte, hint string) (store.Channel, error)
	UpdateChannel(ctx context.Context, by, channelID string, name *string, config []byte, hint string) (store.Channel, error)
	DeleteChannel(ctx context.Context, by, channelID string) error
}

// Errors the API turns into responses.
var (
	ErrNoSecretKey = errors.New("set TOKENKITTY_SECRET_KEY on the server to store notification channels")
	ErrNoSMTP      = errors.New("set TOKENKITTY_SMTP_ADDR and TOKENKITTY_SMTP_FROM on the server to send email")
)

// FieldError says which setting is wrong.
type FieldError struct{ Field, Problem string }

func (e *FieldError) Error() string { return e.Field + ": " + e.Problem }

// Service manages and uses channels.
type Service struct {
	Store  Store
	Box    *auth.Box
	SMTP   SMTP
	Client *http.Client
	// sendMail is smtp.SendMail; tests replace it.
	SendMail func(addr string, a smtp.Auth, from string, to []string, msg []byte) error
}

// label binds a sealed target to its kind, so a webhook's settings cannot be
// read as another kind's.
func label(kind string) string { return "notification-channel:" + kind }

func validName(name string) error {
	if name = strings.TrimSpace(name); name == "" || len(name) > 100 || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return &FieldError{"name", "must be 1 to 100 characters"}
	}
	return nil
}

// Validate checks a channel's kind, name and target.
func (s *Service) Validate(kind, name string, t Target) error {
	if err := validName(name); err != nil {
		return err
	}
	switch kind {
	case KindSlack:
		u, err := url.Parse(t.URL)
		if err != nil || u.Scheme != "https" || (u.Host != "hooks.slack.com" && !strings.HasSuffix(u.Host, ".slack.com")) || u.Path == "" {
			return &FieldError{"url", "must be a Slack incoming webhook URL (https://hooks.slack.com/services/…)"}
		}
	case KindWebhook:
		u, err := url.Parse(t.URL)
		secure := u != nil && (u.Scheme == "https" || u.Scheme == "http" && isLocal(u.Hostname()))
		if err != nil || u.Host == "" || !secure {
			return &FieldError{"url", "must be an https URL (http only for localhost)"}
		}
		if len(t.Secret) > 256 {
			return &FieldError{"secret", "must be at most 256 characters"}
		}
	case KindEmail:
		if s.SMTP.Addr == "" {
			return ErrNoSMTP
		}
		list, err := mail.ParseAddressList(t.To)
		if err != nil || len(list) == 0 || len(list) > 20 {
			return &FieldError{"to", "must be 1 to 20 email addresses, separated by commas"}
		}
	default:
		return &FieldError{"kind", "must be slack, webhook or email"}
	}
	return nil
}

func isLocal(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// Hint is a target as lists show it: the host and the end of a URL, or the recipients.
func Hint(kind string, t Target) string {
	if kind == KindEmail {
		return t.To
	}
	u, err := url.Parse(t.URL)
	if err != nil {
		return ""
	}
	p := u.Path
	if len(p) > 4 {
		p = "…" + p[len(p)-4:]
	}
	return u.Host + p
}

// Create stores a new channel.
func (s *Service) Create(ctx context.Context, by, kind, name string, t Target) (store.Channel, error) {
	if s.Box == nil {
		return store.Channel{}, ErrNoSecretKey
	}
	if err := s.Validate(kind, name, t); err != nil {
		return store.Channel{}, err
	}
	plain, _ := json.Marshal(t) // #nosec G117 -- sealed on the next line, never stored or sent in the clear
	return s.Store.CreateChannel(ctx, by, kind, strings.TrimSpace(name), s.Box.Seal(plain, label(kind)), Hint(kind, t))
}

// Update renames a channel or replaces its target (nil keeps it).
func (s *Service) Update(ctx context.Context, by, channelID string, name *string, t *Target) (store.Channel, error) {
	c, err := s.Store.GetChannel(ctx, channelID)
	if err != nil {
		return store.Channel{}, err
	}
	n := c.Name
	if name != nil {
		if err := validName(*name); err != nil {
			return store.Channel{}, err
		}
		trimmed := strings.TrimSpace(*name)
		name, n = &trimmed, trimmed
	}
	var sealed []byte
	hint := ""
	if t != nil {
		if s.Box == nil {
			return store.Channel{}, ErrNoSecretKey
		}
		if err := s.Validate(c.Kind, n, *t); err != nil {
			return store.Channel{}, err
		}
		plain, _ := json.Marshal(t) // #nosec G117 -- sealed on the next line, never stored or sent in the clear
		sealed, hint = s.Box.Seal(plain, label(c.Kind)), Hint(c.Kind, *t)
	}
	return s.Store.UpdateChannel(ctx, by, channelID, name, sealed, hint)
}

func (s *Service) open(c store.Channel) (Target, error) {
	if s.Box == nil {
		return Target{}, ErrNoSecretKey
	}
	plain, err := s.Box.Open(c.Config, label(c.Kind))
	if err != nil {
		return Target{}, err
	}
	var t Target
	return t, json.Unmarshal(plain, &t)
}

// Send delivers a message to one channel.
func (s *Service) Send(ctx context.Context, channelID string, m Message) error {
	c, err := s.Store.GetChannel(ctx, channelID)
	if err != nil {
		return err
	}
	t, err := s.open(c)
	if err != nil {
		return err
	}
	if err := s.deliver(ctx, c.Kind, t, m); err != nil {
		// name the channel: an alert can go to several
		return fmt.Errorf("%s: %w", c.Name, err)
	}
	return nil
}

func (s *Service) deliver(ctx context.Context, kind string, t Target, m Message) error {
	switch kind {
	case KindSlack:
		text := "*" + m.Title + "*\n" + m.Text
		if m.Link != "" {
			text += "\n<" + m.Link + "|Open Tokenkitty>"
		}
		return s.post(ctx, t.URL, "", map[string]any{"text": text})
	case KindWebhook:
		return s.post(ctx, t.URL, t.Secret, map[string]any{
			"event": m.Event, "title": m.Title, "text": m.Text, "link": m.Link, "data": m.Data, "sent_at": time.Now().UTC().Format(time.RFC3339),
		})
	case KindEmail:
		return s.email(t.To, m)
	}
	return fmt.Errorf("unknown channel kind %q", kind)
}

// Test sends a test message.
func (s *Service) Test(ctx context.Context, channelID string) error {
	return s.Send(ctx, channelID, Message{Event: "test", Title: "Tokenkitty test alert", Text: "Alerts for your budgets will arrive here."})
}

// post sends JSON; with a secret it signs the body (X-Tokenkitty-Signature: sha256=<hex HMAC>).
func (s *Service) post(ctx context.Context, target, secret string, body any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Tokenkitty-Alerts (https://github.com/tokenkitty/tokenkitty)")
	if secret != "" {
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(data)
		req.Header.Set("X-Tokenkitty-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		// the URL is a secret: report the host only
		u, _ := url.Parse(target)
		return fmt.Errorf("could not reach %s", u.Host)
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("the receiver answered %d", resp.StatusCode)
	}
	return nil
}

func (s *Service) email(to string, m Message) error {
	if s.SMTP.Addr == "" {
		return ErrNoSMTP
	}
	list, err := mail.ParseAddressList(to)
	if err != nil {
		return err
	}
	var rcpt []string
	for _, a := range list {
		rcpt = append(rcpt, a.Address)
	}
	body := m.Text
	if m.Link != "" {
		body += "\n\n" + m.Link
	}
	msg := "From: " + s.SMTP.From + "\r\n" +
		"To: " + strings.Join(rcpt, ", ") + "\r\n" +
		"Subject: " + strings.ReplaceAll(m.Title, "\r\n", " ") + "\r\n" +
		"MIME-Version: 1.0\r\nContent-Type: text/plain; charset=utf-8\r\n\r\n" +
		strings.ReplaceAll(body, "\n", "\r\n") + "\r\n"
	var a smtp.Auth
	if s.SMTP.User != "" {
		host, _, _ := net.SplitHostPort(s.SMTP.Addr)
		a = smtp.PlainAuth("", s.SMTP.User, s.SMTP.Password, host)
	}
	send := s.SendMail
	if send == nil {
		send = smtp.SendMail
	}
	if err := send(s.SMTP.Addr, a, s.SMTP.From, rcpt, []byte(msg)); err != nil {
		return fmt.Errorf("could not send email: %w", err)
	}
	return nil
}

// CanStore reports whether channels can be stored (the secret key is set).
func (s *Service) CanStore() bool { return s.Box != nil }

// EmailEnabled reports whether SMTP is configured.
func (s *Service) EmailEnabled() bool { return s.SMTP.Addr != "" }

// List returns every channel.
func (s *Service) List(ctx context.Context) ([]store.Channel, error) {
	return s.Store.ListChannels(ctx)
}

// Delete removes a channel.
func (s *Service) Delete(ctx context.Context, by, channelID string) error {
	return s.Store.DeleteChannel(ctx, by, channelID)
}
