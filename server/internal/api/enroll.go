package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// DeviceStore is what the enrollment and device endpoints need from storage.
type DeviceStore interface {
	Enroll(ctx context.Context, in store.EnrollInput) (store.Enrollment, error)
	DeviceByTokenHash(ctx context.Context, tokenHash string) (store.Device, error)
}

const maxEnrollBody = 16 << 10

var (
	hexHash   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	osName    = regexp.MustCompile(`^[a-z0-9_]{1,20}$`)
	unknownFn = regexp.MustCompile(`unknown field "([^"]*)"`)
)

type enrollRequest struct {
	EnrollCode       string `json:"enroll_code"`
	Email            string `json:"email"`
	HostnameHash     string `json:"hostname_hash"`
	OS               string `json:"os"`
	CollectorVersion string `json:"collector_version"`
}

type enrollResponse struct {
	DeviceID    string `json:"device_id"`
	DeviceToken string `json:"device_token"`
}

func enrollHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var req enrollRequest
		if !decodeStrict(w, r, maxEnrollBody, &req) {
			return
		}
		in, field, problem := validateEnroll(req)
		if field != "" {
			writeFieldError(w, field, problem)
			return
		}

		token := auth.NewDeviceToken()
		in.TokenHash = auth.Hash(token)
		res, err := o.Devices.Enroll(r.Context(), in)
		if errors.Is(err, store.ErrInvalidCode) {
			writeError(w, http.StatusBadRequest, "invalid_enroll_code", "enrollment code is invalid, expired or used up")
			return
		}
		if err != nil {
			o.Logger.Error("enroll failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "enrollment failed")
			return
		}
		o.Logger.Info("device enrolled", "device_id", res.DeviceID, "person_created", res.PersonCreated)
		writeJSON(w, http.StatusCreated, enrollResponse{DeviceID: res.DeviceID, DeviceToken: token})
	}
}

// validateEnroll checks a request and returns the store input, or the first bad field.
func validateEnroll(req enrollRequest) (in store.EnrollInput, field, problem string) {
	code := auth.NormalizeEnrollCode(req.EnrollCode)
	if code == "" {
		return in, "enroll_code", "is required"
	}
	email, ok := normalizeEmail(req.Email)
	if !ok {
		if strings.TrimSpace(req.Email) == "" {
			return in, "email", "is required"
		}
		return in, "email", "is not an email address"
	}
	if req.HostnameHash != "" && !hexHash.MatchString(req.HostnameHash) {
		return in, "hostname_hash", "must be 64 lowercase hex characters"
	}
	if req.OS != "" && !osName.MatchString(req.OS) {
		return in, "os", "must be a short lowercase name such as windows, darwin or linux"
	}
	if len(req.CollectorVersion) > 64 || strings.ContainsAny(req.CollectorVersion, " \t\r\n") {
		return in, "collector_version", "must be at most 64 characters with no spaces"
	}
	return store.EnrollInput{
		CodeHash:         auth.Hash(code),
		Email:            email,
		HostnameHash:     req.HostnameHash,
		OS:               req.OS,
		CollectorVersion: req.CollectorVersion,
	}, "", ""
}

// normalizeEmail lowercases and checks an email address. It is a sanity check,
// not full RFC 5322 validation.
func normalizeEmail(s string) (string, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	local, domain, ok := strings.Cut(s, "@")
	if !ok || local == "" || len(s) > 254 || strings.ContainsAny(s, " \t\r\n,;<>\"") ||
		strings.Contains(domain, "@") || !strings.Contains(domain, ".") ||
		strings.HasPrefix(domain, ".") || strings.HasSuffix(domain, ".") {
		return "", false
	}
	return s, true
}

// decodeStrict reads a JSON body of at most limit bytes into v, rejecting
// unknown fields and trailing data. It writes the error response and returns
// false on failure.
func decodeStrict(w http.ResponseWriter, r *http.Request, limit int64, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil && dec.More() {
		err = errors.New("unexpected data after the JSON object")
	}
	if err == nil {
		return true
	}
	var tooBig *http.MaxBytesError
	switch m := unknownFn.FindStringSubmatch(err.Error()); {
	case errors.As(err, &tooBig):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "request body is too large")
	case m != nil:
		writeFieldError(w, m[1], "unknown field")
	default:
		writeError(w, http.StatusBadRequest, "invalid_json", "request body must be a JSON object")
	}
	return false
}

func writeFieldError(w http.ResponseWriter, field, problem string) {
	writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{
		"code": "invalid_field", "message": field + ": " + problem, "details": map[string]string{"field": field},
	}})
}

type deviceKey struct{}

// requireDevice authenticates a collector by its device token. The device
// always comes from the token, never from the request body.
func requireDevice(o Options, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
		if !ok || !strings.EqualFold(scheme, "Bearer") || !strings.HasPrefix(token, auth.DeviceTokenPrefix) {
			unauthorized(w)
			return
		}
		d, err := o.Devices.DeviceByTokenHash(r.Context(), auth.Hash(token))
		if errors.Is(err, store.ErrNotFound) {
			unauthorized(w)
			return
		}
		if err != nil {
			o.Logger.Error("device lookup failed", "err", err)
			writeError(w, http.StatusInternalServerError, "internal", "authentication failed")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), deviceKey{}, d)))
	}
}

func unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="tokenkitty"`)
	writeError(w, http.StatusUnauthorized, "unauthorized", "missing, invalid or revoked device token")
}

// deviceFrom returns the device authenticated by requireDevice.
func deviceFrom(ctx context.Context) store.Device {
	d, _ := ctx.Value(deviceKey{}).(store.Device)
	return d
}

func deviceHandler(w http.ResponseWriter, r *http.Request) {
	d := deviceFrom(r.Context())
	writeJSON(w, http.StatusOK, map[string]string{
		"device_id":   d.ID,
		"enrolled_at": d.EnrolledAt.UTC().Format(time.RFC3339),
	})
}
