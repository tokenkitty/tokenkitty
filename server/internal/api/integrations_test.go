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
	"github.com/tokenkitty/tokenkitty/server/internal/importers"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

type fakeIntegrations struct {
	creds   importers.Credentials
	enabled *bool
	err     error
	testErr error
	run     importers.Result
	runErr  error
}

func (f *fakeIntegrations) List(context.Context) ([]importers.Status, error) {
	at := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	return []importers.Status{{
		Name: "anthropic", Label: "Anthropic", Fields: []importers.Field{{Name: "api_key", Label: "Admin API key", Secret: true, Required: true}},
		Configured: true, CredentialsSet: []string{"api_key"}, Enabled: true, Run: store.ImporterRun{Cursor: &at, LastError: "503"},
	}}, f.err
}
func (f *fakeIntegrations) Configure(_ context.Context, _, name string, enabled *bool, c importers.Credentials) (importers.Status, error) {
	f.enabled, f.creds = enabled, c
	return importers.Status{Name: name}, f.err
}
func (f *fakeIntegrations) Remove(context.Context, string, string) error { return f.err }
func (f *fakeIntegrations) Test(_ context.Context, _ string, c importers.Credentials) error {
	f.creds = c
	if f.err != nil {
		return f.err
	}
	return f.testErr
}
func (f *fakeIntegrations) RunNow(context.Context, string) (importers.Result, error) {
	return f.run, f.runErr
}
func (f *fakeIntegrations) CanStoreCredentials() bool { return true }

func integrationsHandler(f *fakeIntegrations) http.Handler {
	u := newFakeUsers()
	u.sessions[auth.Hash(adminToken)] = "admin@example.com"
	u.sessions[auth.Hash("tk_ses_viewer")] = "oidc@example.com"
	return NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil }, Users: u, Integrations: f})
}

func TestIntegrationEndpoints(t *testing.T) {
	f := &fakeIntegrations{}
	h := integrationsHandler(f)

	if rec := send(h, "tk_ses_viewer", "GET", "/api/v1/integrations", ""); rec.Code != 403 {
		t.Errorf("viewer: %d", rec.Code)
	}
	rec := send(h, adminToken, "GET", "/api/v1/integrations", "")
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, `"credentials_set":["api_key"]`) || !strings.Contains(body, `"imported_until":"2026-12-03T12:00:00Z"`) ||
		!strings.Contains(body, `"secret_key_set":true`) || !strings.Contains(body, `"last_error":"503"`) {
		t.Errorf("list: %d %s", rec.Code, body)
	}

	rec = send(h, adminToken, "PUT", "/api/v1/integrations/anthropic", `{"enabled":true,"credentials":{"api_key":"sk-1"}}`)
	if rec.Code != 200 || f.enabled == nil || !*f.enabled || f.creds["api_key"] != "sk-1" {
		t.Errorf("configure: %d %v %v", rec.Code, f.enabled, f.creds)
	}
	if strings.Contains(rec.Body.String(), "sk-1") {
		t.Error("the key is echoed back")
	}
	if rec := send(h, adminToken, "PUT", "/api/v1/integrations/anthropic", `{"enable":true}`); rec.Code != 400 {
		t.Errorf("unknown field: %d", rec.Code)
	}

	// test: a rejected key is a normal answer
	f.testErr = errors.New("401 invalid x-api-key")
	rec = send(h, adminToken, "POST", "/api/v1/integrations/anthropic/test", `{"credentials":{"api_key":"bad"}}`)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":false`) || !strings.Contains(rec.Body.String(), "401") {
		t.Errorf("test with a bad key: %d %s", rec.Code, rec.Body)
	}
	f.testErr = nil
	if rec := send(h, adminToken, "POST", "/api/v1/integrations/anthropic/test", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Errorf("test with stored credentials: %d %s", rec.Code, rec.Body)
	}

	// run: success, vendor failure after the run started, and refusals before it
	from, to := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 3, 0, 0, 0, 0, time.UTC)
	f.run = importers.Result{From: from, To: to, Fetched: 5, Ingest: store.IngestResult{Accepted: 3, Duplicates: 2}}
	if rec := send(h, adminToken, "POST", "/api/v1/integrations/anthropic/run", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"accepted":3`) {
		t.Errorf("run: %d %s", rec.Code, rec.Body)
	}
	f.runErr = errors.New("503 from vendor")
	if rec := send(h, adminToken, "POST", "/api/v1/integrations/anthropic/run", ""); rec.Code != 502 || !strings.Contains(rec.Body.String(), "503") {
		t.Errorf("vendor failure: %d %s", rec.Code, rec.Body)
	}

	cases := []struct {
		err    error
		status int
		code   string
	}{
		{importers.ErrUnknown, 404, "not_found"},
		{importers.ErrNoSecretKey, 409, "no_secret_key"},
		{importers.ErrNotConfigured, 409, "not_configured"},
		{importers.ErrBusy, 409, "busy"},
		{&importers.FieldError{Field: "api_key", Problem: "is required"}, 400, "invalid_field"},
	}
	for _, tc := range cases {
		g := &fakeIntegrations{err: tc.err, runErr: tc.err}
		h := integrationsHandler(g)
		for _, req := range [][3]string{{"PUT", "/api/v1/integrations/x", `{}`}, {"POST", "/api/v1/integrations/x/run", ``}} {
			rec := send(h, adminToken, req[0], req[1], req[2])
			if rec.Code != tc.status || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
				t.Errorf("%v on %s %s: %d %s", tc.err, req[0], req[1], rec.Code, rec.Body)
			}
		}
	}
}
