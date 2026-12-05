package api

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/notify"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

type fakeChannels struct {
	kind, name string
	target     *notify.Target
	newName    *string
	err        error
	testErr    error
}

func (f *fakeChannels) List(context.Context) ([]store.Channel, error) {
	return []store.Channel{{ID: personX, Kind: "slack", Name: "Leads", Hint: "hooks.slack.com…abcd", Config: []byte("sealed"), CreatedAt: time.Now()}}, f.err
}
func (f *fakeChannels) Create(_ context.Context, _, kind, name string, t notify.Target) (store.Channel, error) {
	f.kind, f.name, f.target = kind, name, &t
	return store.Channel{ID: personX, Kind: kind, Name: name, Hint: "hint"}, f.err
}
func (f *fakeChannels) Update(_ context.Context, _, _ string, name *string, t *notify.Target) (store.Channel, error) {
	f.newName, f.target = name, t
	return store.Channel{ID: personX, Kind: "webhook", Name: "Ops"}, f.err
}
func (f *fakeChannels) Delete(context.Context, string, string) error { return f.err }
func (f *fakeChannels) Test(context.Context, string) error {
	if f.err != nil {
		return f.err
	}
	return f.testErr
}
func (f *fakeChannels) CanStore() bool     { return true }
func (f *fakeChannels) EmailEnabled() bool { return false }

func channelHandler(f *fakeChannels) http.Handler {
	u := newFakeUsers()
	u.sessions[auth.Hash(adminToken)] = "admin@example.com"
	u.sessions[auth.Hash("tk_ses_viewer")] = "oidc@example.com"
	return NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil }, Users: u, Channels: f})
}

func TestChannelEndpoints(t *testing.T) {
	f := &fakeChannels{}
	h := channelHandler(f)
	if rec := send(h, "tk_ses_viewer", "GET", "/api/v1/channels", ""); rec.Code != 403 {
		t.Errorf("viewer: %d", rec.Code)
	}
	rec := send(h, adminToken, "GET", "/api/v1/channels", "")
	if rec.Code != 200 || strings.Contains(rec.Body.String(), "sealed") || !strings.Contains(rec.Body.String(), `"email_enabled":false`) ||
		!strings.Contains(rec.Body.String(), `"hint":"hooks.slack.com…abcd"`) {
		t.Errorf("list: %d %s", rec.Code, rec.Body)
	}

	rec = send(h, adminToken, "POST", "/api/v1/channels", `{"kind":"webhook","name":"Ops","url":"https://ops.example.com/hook","secret":"s3"}`)
	if rec.Code != 201 || f.kind != "webhook" || f.target.URL != "https://ops.example.com/hook" || f.target.Secret != "s3" {
		t.Errorf("create: %d %+v", rec.Code, f.target)
	}
	if strings.Contains(rec.Body.String(), "ops.example.com/hook") || strings.Contains(rec.Body.String(), "s3") {
		t.Error("create echoes the target")
	}

	// rename only: the target is kept
	rec = send(h, adminToken, "PATCH", "/api/v1/channels/"+personX, `{"name":"Ops team"}`)
	if rec.Code != 200 || f.target != nil || *f.newName != "Ops team" {
		t.Errorf("rename: %d %v %v", rec.Code, f.target, f.newName)
	}
	if rec := send(h, adminToken, "PATCH", "/api/v1/channels/"+personX, `{"kind":"email"}`); rec.Code != 400 {
		t.Errorf("kind change: %d", rec.Code)
	}

	f.testErr = errors.New("the receiver answered 410")
	rec = send(h, adminToken, "POST", "/api/v1/channels/"+personX+"/test", "")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":false`) || !strings.Contains(rec.Body.String(), "410") {
		t.Errorf("failed test: %d %s", rec.Code, rec.Body)
	}

	cases := []struct {
		err    error
		status int
	}{
		{&notify.FieldError{Field: "url", Problem: "bad"}, 400},
		{store.ErrNotFound, 404},
		{notify.ErrNoSecretKey, 409},
		{notify.ErrNoSMTP, 409},
	}
	for _, tc := range cases {
		g := &fakeChannels{err: tc.err}
		if rec := send(channelHandler(g), adminToken, "POST", "/api/v1/channels", `{"kind":"email","name":"x","to":"a@example.com"}`); rec.Code != tc.status {
			t.Errorf("%v: %d", tc.err, rec.Code)
		}
	}
}
