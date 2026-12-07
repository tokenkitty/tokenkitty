package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/tokenkitty/tokenkitty/internal/id"
	"github.com/tokenkitty/tokenkitty/pricing"
)

// ErrInvalidCode means an enrollment code is unknown, revoked, expired or used
// up. Callers get the same error in every case, so a guess reveals nothing.
var ErrInvalidCode = errors.New("enrollment code is invalid, expired or used up")

// ErrNotFound means the requested row does not exist (or a device is revoked).
var ErrNotFound = errors.New("not found")

// Store runs queries for one organization.
type Store struct {
	db     *pgxpool.Pool
	orgID  string
	prices *pricing.Table
	now    func() time.Time
	// RawRetention is how long raw usage events are kept (D65); 0 keeps them.
	// Older events are refused at ingest, so the daily totals never count an
	// event whose raw copy was deleted again.
	RawRetention time.Duration
}

// New returns a Store for the organization orgID that estimates costs with prices.
func New(db *pgxpool.Pool, orgID string, prices *pricing.Table) *Store {
	return &Store{db: db, orgID: orgID, prices: prices, now: time.Now}
}

// EnrollCode describes an enrollment code. The code itself is never stored.
type EnrollCode struct {
	ID        string
	Label     string
	MaxUses   int // 0 means unlimited until expiry
	Uses      int
	ExpiresAt time.Time
	RevokedAt *time.Time
}

// CreateEnrollCode stores an enrollment code by its hash. maxUses 0 means unlimited until ttl ends.
func (s *Store) CreateEnrollCode(ctx context.Context, codeHash, label string, maxUses int, ttl time.Duration) (EnrollCode, error) {
	if ttl <= 0 {
		return EnrollCode{}, errors.New("an enrollment code needs a positive lifetime")
	}
	if maxUses < 0 {
		return EnrollCode{}, errors.New("max uses cannot be negative")
	}
	c := EnrollCode{ID: id.New(), Label: label, MaxUses: maxUses, ExpiresAt: s.now().Add(ttl).UTC().Truncate(time.Microsecond)}
	var max *int
	if maxUses > 0 {
		max = &maxUses
	}
	_, err := s.db.Exec(ctx, `INSERT INTO enrollment_codes (id, org_id, code_hash, label, max_uses, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6)`, c.ID, s.orgID, codeHash, label, max, c.ExpiresAt)
	if err != nil {
		return EnrollCode{}, fmt.Errorf("create enrollment code: %w", err)
	}
	if err := audit(ctx, s.db, "", "enroll_code.create", map[string]any{"code_id": c.ID, "label": label, "max_uses": maxUses, "expires_at": c.ExpiresAt}); err != nil {
		return EnrollCode{}, err
	}
	return c, nil
}

// RevokeEnrollCode stops a code from enrolling more devices.
func (s *Store) RevokeEnrollCode(ctx context.Context, codeID string) error {
	tag, err := s.db.Exec(ctx, `UPDATE enrollment_codes SET revoked_at = now()
		WHERE id = $1 AND org_id = $2 AND revoked_at IS NULL`, codeID, s.orgID)
	if err != nil {
		return fmt.Errorf("revoke enrollment code: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return audit(ctx, s.db, "", "enroll_code.revoke", map[string]any{"code_id": codeID})
}

// EnrollInput is a validated enrollment request.
type EnrollInput struct {
	CodeHash         string
	Email            string // lowercase
	TokenHash        string // hash of the device token returned to the collector
	HostnameHash     string
	OS               string
	CollectorVersion string
}

// Enrollment is the result of a successful enrollment.
type Enrollment struct {
	DeviceID      string
	PersonID      string
	PersonCreated bool
}

// Enroll uses an enrollment code to register a device. It finds or creates the
// person with the email (ignoring case) and links the new device's actor to them.
func (s *Store) Enroll(ctx context.Context, in EnrollInput) (Enrollment, error) {
	var out Enrollment
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var (
			codeID    string
			maxUses   *int
			uses      int
			expiresAt time.Time
			revokedAt *time.Time
		)
		err := tx.QueryRow(ctx, `SELECT id::text, max_uses, uses, expires_at, revoked_at FROM enrollment_codes
			WHERE org_id = $1 AND code_hash = $2 FOR UPDATE`, s.orgID, in.CodeHash).
			Scan(&codeID, &maxUses, &uses, &expiresAt, &revokedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrInvalidCode
		}
		if err != nil {
			return err
		}
		if revokedAt != nil || !s.now().Before(expiresAt) || (maxUses != nil && uses >= *maxUses) {
			return ErrInvalidCode
		}
		if _, err := tx.Exec(ctx, `UPDATE enrollment_codes SET uses = uses + 1 WHERE id = $1`, codeID); err != nil {
			return err
		}

		personID := id.New()
		display, _, _ := strings.Cut(in.Email, "@")
		tag, err := tx.Exec(ctx, `INSERT INTO people (id, org_id, display_name, primary_email) VALUES ($1, $2, $3, $4)
			ON CONFLICT (org_id, lower(primary_email)) DO NOTHING`, personID, s.orgID, display, in.Email)
		if err != nil {
			return err
		}
		out.PersonCreated = tag.RowsAffected() == 1
		if err := tx.QueryRow(ctx, `SELECT id::text FROM people WHERE org_id = $1 AND lower(primary_email) = lower($2)`,
			s.orgID, in.Email).Scan(&out.PersonID); err != nil {
			return err
		}

		out.DeviceID = id.New()
		if _, err := tx.Exec(ctx, `INSERT INTO devices (id, org_id, hostname_hash, os, token_hash, enrollment_code_id, collector_version)
			VALUES ($1, $2, $3, $4, $5, $6, $7)`,
			out.DeviceID, s.orgID, nullable(in.HostnameHash), nullable(in.OS), in.TokenHash, codeID, nullable(in.CollectorVersion)); err != nil {
			return err
		}
		_, err = tx.Exec(ctx, `INSERT INTO actors (id, org_id, kind, value, person_id) VALUES ($1, $2, 'device', $3, $4)`,
			id.New(), s.orgID, out.DeviceID, out.PersonID)
		return err
	})
	if errors.Is(err, ErrInvalidCode) {
		return Enrollment{}, err
	}
	if err != nil {
		return Enrollment{}, fmt.Errorf("enroll device: %w", err)
	}
	return out, nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// Device is an enrolled device.
type Device struct {
	ID         string
	ActorID    string
	EnrolledAt time.Time
}

// DeviceByTokenHash returns the active device whose token hashes to tokenHash,
// and notes that it was seen. Revoked devices return ErrNotFound.
func (s *Store) DeviceByTokenHash(ctx context.Context, tokenHash string) (Device, error) {
	var d Device
	err := s.db.QueryRow(ctx, `SELECT d.id::text, a.id::text, d.enrolled_at FROM devices d
		JOIN actors a ON a.org_id = d.org_id AND a.kind = 'device' AND a.value = d.id::text
		WHERE d.org_id = $1 AND d.token_hash = $2 AND d.revoked_at IS NULL`, s.orgID, tokenHash).
		Scan(&d.ID, &d.ActorID, &d.EnrolledAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return Device{}, ErrNotFound
	}
	if err != nil {
		return Device{}, fmt.Errorf("look up device: %w", err)
	}
	// record activity at most once a minute
	if _, err := s.db.Exec(ctx, `UPDATE devices SET last_seen_at = now()
		WHERE id = $1 AND (last_seen_at IS NULL OR last_seen_at < now() - interval '1 minute')`, d.ID); err != nil {
		return Device{}, fmt.Errorf("touch device: %w", err)
	}
	return d, nil
}

// DeviceSummary is one row of the device list.
type DeviceSummary struct {
	ID         string
	Email      string
	OS         string
	EnrolledAt time.Time
	LastSeenAt *time.Time
	RevokedAt  *time.Time
}

// ListDevices returns every device, newest first.
func (s *Store) ListDevices(ctx context.Context) ([]DeviceSummary, error) {
	rows, err := s.db.Query(ctx, `SELECT d.id::text, coalesce(p.primary_email, ''), coalesce(d.os, ''), d.enrolled_at, d.last_seen_at, d.revoked_at
		FROM devices d
		LEFT JOIN actors a ON a.org_id = d.org_id AND a.kind = 'device' AND a.value = d.id::text
		LEFT JOIN people p ON p.id = a.person_id
		WHERE d.org_id = $1 ORDER BY d.enrolled_at DESC, d.id DESC`, s.orgID)
	if err != nil {
		return nil, fmt.Errorf("list devices: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (DeviceSummary, error) {
		var d DeviceSummary
		err := r.Scan(&d.ID, &d.Email, &d.OS, &d.EnrolledAt, &d.LastSeenAt, &d.RevokedAt)
		return d, err
	})
}

// RevokeDevice stops a device's token from working.
func (s *Store) RevokeDevice(ctx context.Context, deviceID string) error {
	tag, err := s.db.Exec(ctx, `UPDATE devices SET revoked_at = now()
		WHERE id::text = $1 AND org_id = $2 AND revoked_at IS NULL`, deviceID, s.orgID)
	if err != nil {
		return fmt.Errorf("revoke device: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return audit(ctx, s.db, "", "device.revoke", map[string]any{"device_id": deviceID})
}
