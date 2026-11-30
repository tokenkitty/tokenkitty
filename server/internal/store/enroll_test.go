package store

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pricing"
)

func newTestStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	db, _ := testDB(t)
	org, _, err := EnsureOrg(context.Background(), db, "Acme", "UTC")
	if err != nil {
		t.Fatal(err)
	}
	clock := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	s := New(db, org.ID, pricing.Default())
	s.now = func() time.Time { return clock }
	return s, &clock
}

func enrollWith(s *Store, code, email, token string) (Enrollment, error) {
	return s.Enroll(context.Background(), EnrollInput{
		CodeHash: code, Email: email, TokenHash: token, OS: "windows", CollectorVersion: "0.1.0",
	})
}

func TestEnrollCodes(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		maxUses int
		ttl     time.Duration
		prepare func(s *Store, clock *time.Time, codeID string)
		uses    int // enrollments to attempt
		wantOK  int // of which succeed
	}{
		{"single use", 1, time.Hour, nil, 3, 1},
		{"three uses", 3, time.Hour, nil, 5, 3},
		{"unlimited until expiry", 0, time.Hour, nil, 5, 5},
		{"expired", 0, time.Hour, func(_ *Store, clock *time.Time, _ string) { *clock = clock.Add(time.Hour) }, 1, 0},
		{"revoked", 0, time.Hour, func(s *Store, _ *time.Time, id string) {
			if err := s.RevokeEnrollCode(ctx, id); err != nil {
				panic(err)
			}
		}, 1, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, clock := newTestStore(t)
			code, err := s.CreateEnrollCode(ctx, "code-hash", "test", tt.maxUses, tt.ttl)
			if err != nil {
				t.Fatal(err)
			}
			if tt.prepare != nil {
				tt.prepare(s, clock, code.ID)
			}
			ok := 0
			for i := range tt.uses {
				_, err := enrollWith(s, "code-hash", "dev@example.com", "token-"+string(rune('a'+i)))
				switch {
				case err == nil:
					ok++
				case !errors.Is(err, ErrInvalidCode):
					t.Fatalf("unexpected error: %v", err)
				}
			}
			if ok != tt.wantOK {
				t.Errorf("%d enrollments succeeded, want %d", ok, tt.wantOK)
			}
		})
	}

	t.Run("unknown code", func(t *testing.T) {
		s, _ := newTestStore(t)
		if _, err := enrollWith(s, "nope", "dev@example.com", "t"); !errors.Is(err, ErrInvalidCode) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestEnrollPeople(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	if _, err := s.CreateEnrollCode(ctx, "code", "", 0, time.Hour); err != nil {
		t.Fatal(err)
	}

	a, err := enrollWith(s, "code", "Dev@X.com", "token-a")
	if err != nil || !a.PersonCreated {
		t.Fatalf("first: %+v %v", a, err)
	}
	b, err := enrollWith(s, "code", "dev@x.com", "token-b")
	if err != nil || b.PersonCreated || b.PersonID != a.PersonID {
		t.Fatalf("second device for the same email in other case: %+v %v (first %+v)", b, err, a)
	}
	if a.DeviceID == b.DeviceID {
		t.Error("two enrollments share a device")
	}

	// each device actor points at the person
	var n int
	if err := s.db.QueryRow(ctx, `SELECT count(*) FROM actors WHERE kind = 'device' AND person_id = $1`, a.PersonID).Scan(&n); err != nil || n != 2 {
		t.Errorf("device actors for person = %d, %v", n, err)
	}
	var display string
	if err := s.db.QueryRow(ctx, `SELECT display_name FROM people WHERE id = $1`, a.PersonID).Scan(&display); err != nil || display != "Dev" {
		t.Errorf("display name = %q, %v", display, err)
	}

	// many machines enrolling the same new email at once make one person
	var wg sync.WaitGroup
	people := make(chan string, 6)
	for i := range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e, err := enrollWith(s, "code", "new@x.com", "concurrent-"+string(rune('a'+i)))
			if err != nil {
				t.Error(err)
				return
			}
			people <- e.PersonID
		}()
	}
	wg.Wait()
	close(people)
	first := ""
	for p := range people {
		if first == "" {
			first = p
		} else if p != first {
			t.Errorf("concurrent enrollments made different people: %s, %s", first, p)
		}
	}
}

func TestDeviceTokens(t *testing.T) {
	ctx := context.Background()
	s, _ := newTestStore(t)
	if _, err := s.CreateEnrollCode(ctx, "code", "", 1, time.Hour); err != nil {
		t.Fatal(err)
	}
	e, err := enrollWith(s, "code", "dev@x.com", "token-hash")
	if err != nil {
		t.Fatal(err)
	}

	d, err := s.DeviceByTokenHash(ctx, "token-hash")
	if err != nil || d.ID != e.DeviceID || d.ActorID == "" {
		t.Fatalf("lookup: %+v %v", d, err)
	}
	if _, err := s.DeviceByTokenHash(ctx, "other"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown token: %v", err)
	}

	list, err := s.ListDevices(ctx)
	if err != nil || len(list) != 1 || list[0].Email != "dev@x.com" || list[0].LastSeenAt == nil {
		t.Fatalf("list: %+v %v", list, err)
	}

	if err := s.RevokeDevice(ctx, e.DeviceID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DeviceByTokenHash(ctx, "token-hash"); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoked token still works: %v", err)
	}
	if err := s.RevokeDevice(ctx, e.DeviceID); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking twice: %v", err)
	}
	if err := s.RevokeDevice(ctx, "not-a-uuid"); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoking unknown id: %v", err)
	}
}
