package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

type fakeDevices struct {
	validCode string // normalized code that works
	got       store.EnrollInput
	devices   map[string]store.Device // by token hash
	err       error
}

func (f *fakeDevices) Enroll(_ context.Context, in store.EnrollInput) (store.Enrollment, error) {
	if f.err != nil {
		return store.Enrollment{}, f.err
	}
	if in.CodeHash != auth.Hash(f.validCode) {
		return store.Enrollment{}, store.ErrInvalidCode
	}
	f.got = in
	return store.Enrollment{DeviceID: "dev-1", PersonID: "person-1"}, nil
}

func (f *fakeDevices) DeviceByTokenHash(_ context.Context, hash string) (store.Device, error) {
	if f.err != nil {
		return store.Device{}, f.err
	}
	d, ok := f.devices[hash]
	if !ok {
		return store.Device{}, store.ErrNotFound
	}
	return d, nil
}

func deviceHandlerFor(f *fakeDevices) http.Handler {
	return NewHandler(Options{
		Logger:  slog.New(slog.DiscardHandler),
		Ready:   func(context.Context) error { return nil },
		Devices: f,
	})
}

func post(h http.Handler, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/enroll", strings.NewReader(body)))
	return rec
}

const code = "ENR-7K2QD-M4XRT-9BWZC-H3N8P"

func TestEnrollSuccess(t *testing.T) {
	f := &fakeDevices{validCode: code}
	rec := post(deviceHandlerFor(f), `{"enroll_code":" enr-7k2qd-m4xrt-9bwzc-h3n8p ","email":" Dev@Example.COM ",
		"hostname_hash":"`+strings.Repeat("a", 64)+`","os":"windows","collector_version":"0.1.0"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	var resp enrollResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if resp.DeviceID != "dev-1" || !strings.HasPrefix(resp.DeviceToken, "tk_dev_") {
		t.Errorf("response %+v", resp)
	}
	// the store gets the email lowercased and only a hash of the token
	if f.got.Email != "dev@example.com" || f.got.TokenHash != auth.Hash(resp.DeviceToken) || strings.Contains(f.got.TokenHash, "tk_dev_") {
		t.Errorf("store input %+v", f.got)
	}
}

func TestEnrollRejects(t *testing.T) {
	ok := `"enroll_code":"` + code + `","email":"dev@example.com"`
	tests := []struct {
		name   string
		body   string
		status int
		code   string
		field  string
	}{
		{"missing email", `{"enroll_code":"` + code + `"}`, 400, "invalid_field", "email"},
		{"blank email", `{"enroll_code":"` + code + `","email":"  "}`, 400, "invalid_field", "email"},
		{"bad email", `{"enroll_code":"` + code + `","email":"dev.example.com"}`, 400, "invalid_field", "email"},
		{"missing code", `{"email":"dev@example.com"}`, 400, "invalid_field", "enroll_code"},
		{"unknown field", `{` + ok + `,"device_id":"x"}`, 400, "invalid_field", "device_id"},
		{"bad hostname hash", `{` + ok + `,"hostname_hash":"MyLaptop"}`, 400, "invalid_field", "hostname_hash"},
		{"bad os", `{` + ok + `,"os":"Windows 11"}`, 400, "invalid_field", "os"},
		{"bad version", `{` + ok + `,"collector_version":"0.1 beta"}`, 400, "invalid_field", "collector_version"},
		{"wrong code", `{"enroll_code":"ENR-WRONG","email":"dev@example.com"}`, 400, "invalid_enroll_code", ""},
		{"not json", `hello`, 400, "invalid_json", ""},
		{"trailing data", `{` + ok + `} {}`, 400, "invalid_json", ""},
		{"too large", `{"email":"` + strings.Repeat("a", 20000) + `"}`, 413, "too_large", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := post(deviceHandlerFor(&fakeDevices{validCode: code}), tt.body)
			var e struct {
				Error struct {
					Code    string            `json:"code"`
					Details map[string]string `json:"details"`
				} `json:"error"`
			}
			_ = json.Unmarshal(rec.Body.Bytes(), &e)
			if rec.Code != tt.status || e.Error.Code != tt.code || e.Error.Details["field"] != tt.field {
				t.Errorf("got %d %s, want %d %s field %q", rec.Code, rec.Body, tt.status, tt.code, tt.field)
			}
		})
	}
}

func TestEnrollStoreFailure(t *testing.T) {
	rec := post(deviceHandlerFor(&fakeDevices{validCode: code, err: errors.New("db down")}),
		`{"enroll_code":"`+code+`","email":"dev@example.com"}`)
	if rec.Code != 500 || strings.Contains(rec.Body.String(), "db down") {
		t.Errorf("got %d %s", rec.Code, rec.Body)
	}
}

func TestDeviceAuth(t *testing.T) {
	token := auth.NewDeviceToken()
	f := &fakeDevices{devices: map[string]store.Device{
		auth.Hash(token): {ID: "dev-1", EnrolledAt: time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)},
	}}
	h := deviceHandlerFor(f)
	tests := []struct {
		name   string
		header string
		status int
	}{
		{"valid token", "Bearer " + token, 200},
		{"lowercase scheme", "bearer " + token, 200},
		{"no header", "", 401},
		{"unknown token", "Bearer " + auth.NewDeviceToken(), 401},
		{"not a device token", "Bearer abc", 401},
		{"basic auth", "Basic " + token, 401},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/api/v1/device", nil)
			if tt.header != "" {
				req.Header.Set("Authorization", tt.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.status {
				t.Fatalf("got %d %s", rec.Code, rec.Body)
			}
			if tt.status == 200 && !strings.Contains(rec.Body.String(), `"device_id":"dev-1"`) {
				t.Errorf("body %s", rec.Body)
			}
			if tt.status == 401 && rec.Header().Get("WWW-Authenticate") == "" {
				t.Error("401 without WWW-Authenticate")
			}
		})
	}
}

func TestNormalizeEmail(t *testing.T) {
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"Dev@Example.com", "dev@example.com", true},
		{"  a.b+tag@sub.example.org ", "a.b+tag@sub.example.org", true},
		{"dev@localhost", "", false},
		{"@example.com", "", false},
		{"dev@", "", false},
		{"dev@@example.com", "", false},
		{"dev @example.com", "", false},
		{"dev@example.com.", "", false},
		{"a@b.c, x@y.z", "", false},
	}
	for _, tt := range tests {
		if got, ok := normalizeEmail(tt.in); got != tt.want || ok != tt.ok {
			t.Errorf("normalizeEmail(%q) = %q %v", tt.in, got, ok)
		}
	}
}
