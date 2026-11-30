package client

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNormalizeServerURL(t *testing.T) {
	tests := []struct {
		in       string
		want     string
		insecure bool
		bad      bool
	}{
		{in: "https://tk.example.com/", want: "https://tk.example.com"},
		{in: " https://tk.example.com:8443/tokenkitty/ ", want: "https://tk.example.com:8443/tokenkitty"},
		{in: "http://localhost:8080", want: "http://localhost:8080"},
		{in: "http://127.0.0.1:8080", want: "http://127.0.0.1:8080"},
		{in: "http://tk.example.com", want: "http://tk.example.com", insecure: true},
		{in: "tk.example.com", bad: true},
		{in: "ftp://tk.example.com", bad: true},
		{in: "https://user:pass@tk.example.com", bad: true},
		{in: "https://tk.example.com/?x=1", bad: true},
		{in: "", bad: true},
	}
	for _, tt := range tests {
		got, insecure, err := NormalizeServerURL(tt.in)
		if (err != nil) != tt.bad || got != tt.want || insecure != tt.insecure {
			t.Errorf("NormalizeServerURL(%q) = %q, %v, %v", tt.in, got, insecure, err)
		}
	}
}

func TestEnrollAndWhoAmI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/enroll":
			var req EnrollRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			if req.EnrollCode != "ENR-GOOD" {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"error":{"code":"invalid_enroll_code","message":"enrollment code is invalid, expired or used up"}}`))
				return
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"device_id":"dev-1","device_token":"tk_dev_abc"}`))
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/device":
			if r.Header.Get("Authorization") != "Bearer tk_dev_abc" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":{"code":"unauthorized","message":"missing, invalid or revoked device token"}}`))
				return
			}
			_, _ = w.Write([]byte(`{"device_id":"dev-1","enrolled_at":"2026-11-30T12:00:00Z"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	ctx := context.Background()

	res, err := New(srv.URL, "").Enroll(ctx, EnrollRequest{EnrollCode: "ENR-GOOD", Email: "dev@example.com"})
	if err != nil || res.DeviceID != "dev-1" || res.DeviceToken != "tk_dev_abc" {
		t.Fatalf("Enroll = %+v, %v", res, err)
	}

	_, err = New(srv.URL, "").Enroll(ctx, EnrollRequest{EnrollCode: "ENR-BAD", Email: "dev@example.com"})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 400 || apiErr.Code != "invalid_enroll_code" {
		t.Fatalf("bad code: %v", err)
	}

	d, err := New(srv.URL, "tk_dev_abc").WhoAmI(ctx)
	if err != nil || d.DeviceID != "dev-1" {
		t.Fatalf("WhoAmI = %+v, %v", d, err)
	}
	if _, err := New(srv.URL, "tk_dev_revoked").WhoAmI(ctx); !errors.As(err, &apiErr) || apiErr.Status != 401 {
		t.Fatalf("revoked token: %v", err)
	}
}

func TestServerDown(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	url := srv.URL
	srv.Close()
	if _, err := New(url, "").WhoAmI(context.Background()); err == nil {
		t.Error("no error for a stopped server")
	}
}
