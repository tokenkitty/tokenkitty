// Package client talks to a Tokenkitty server's collector API.
package client

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// APIError is an error response from the server.
type APIError struct {
	Status  int
	Code    string
	Message string
}

func (e *APIError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("server returned %d", e.Status)
	}
	return e.Message
}

// Client calls the server. Token is the device token, empty before enrolling.
type Client struct {
	BaseURL string
	Token   string
	HTTP    *http.Client
}

// New returns a client for the server at baseURL.
func New(baseURL, token string) *Client {
	return &Client{BaseURL: baseURL, Token: token, HTTP: &http.Client{Timeout: 30 * time.Second}}
}

// NormalizeServerURL checks a server URL typed by a person and returns it
// without a trailing slash. insecure reports plain HTTP to another machine.
func NormalizeServerURL(s string) (normalized string, insecure bool, err error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", false, fmt.Errorf("invalid server URL %q: use https://host[:port]", s)
	}
	host := u.Hostname()
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	return strings.TrimRight(u.Scheme+"://"+u.Host+u.Path, "/"), u.Scheme == "http" && !local, nil
}

// EnrollRequest is sent to POST /api/v1/enroll.
type EnrollRequest struct {
	EnrollCode       string `json:"enroll_code"`
	Email            string `json:"email"`
	HostnameHash     string `json:"hostname_hash,omitempty"`
	OS               string `json:"os,omitempty"`
	CollectorVersion string `json:"collector_version,omitempty"`
}

// EnrollResponse is the server's answer to a successful enrollment.
type EnrollResponse struct {
	DeviceID    string `json:"device_id"`
	DeviceToken string `json:"device_token"`
}

// Enroll registers this machine.
func (c *Client) Enroll(ctx context.Context, req EnrollRequest) (EnrollResponse, error) {
	var res EnrollResponse
	err := c.do(ctx, http.MethodPost, "/api/v1/enroll", req, http.StatusCreated, &res)
	if err == nil && (res.DeviceID == "" || res.DeviceToken == "") {
		err = errors.New("server returned an incomplete enrollment")
	}
	return res, err
}

// Device is what the server knows about this machine.
type Device struct {
	DeviceID   string `json:"device_id"`
	EnrolledAt string `json:"enrolled_at"`
}

// WhoAmI returns the device the token belongs to.
func (c *Client) WhoAmI(ctx context.Context) (Device, error) {
	var d Device
	return d, c.do(ctx, http.MethodGet, "/api/v1/device", nil, http.StatusOK, &d)
}

// IngestResponse is the server's answer to a batch of events.
type IngestResponse struct {
	Accepted   int `json:"accepted"`
	Duplicates int `json:"duplicates"`
	Rejected   []struct {
		Index  int    `json:"index"`
		Reason string `json:"reason"`
	} `json:"rejected"`
}

// SendEvents uploads already-encoded events in one gzipped request.
func (c *Client) SendEvents(ctx context.Context, events []json.RawMessage) (IngestResponse, error) {
	var res IngestResponse
	body, err := json.Marshal(map[string][]json.RawMessage{"events": events})
	if err != nil {
		return res, err
	}
	var zipped bytes.Buffer
	zw := gzip.NewWriter(&zipped)
	if _, err := zw.Write(body); err != nil {
		return res, err
	}
	if err := zw.Close(); err != nil {
		return res, err
	}
	return res, c.send(ctx, http.MethodPost, "/api/v1/ingest/events", &zipped, "gzip", http.StatusOK, &res)
}

func (c *Client) do(ctx context.Context, method, path string, body any, want int, out any) error {
	if body == nil {
		return c.send(ctx, method, path, nil, "", want, out)
	}
	b, err := json.Marshal(body)
	if err != nil {
		return err
	}
	return c.send(ctx, method, path, bytes.NewReader(b), "", want, out)
}

func (c *Client) send(ctx context.Context, method, path string, r io.Reader, encoding string, want int, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, r)
	if err != nil {
		return err
	}
	if r != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if encoding != "" {
		req.Header.Set("Content-Encoding", encoding)
	}
	if c.Token != "" {
		req.Header.Set("Authorization", "Bearer "+c.Token)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("contact server: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode != want {
		apiErr := &APIError{Status: resp.StatusCode}
		var e struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(data, &e) == nil {
			apiErr.Code, apiErr.Message = e.Error.Code, e.Error.Message
		}
		return apiErr
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("server sent an unexpected response: %w", err)
	}
	return nil
}
