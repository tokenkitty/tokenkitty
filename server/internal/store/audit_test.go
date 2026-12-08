package store

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/pkg/event"
)

func TestAuditLog(t *testing.T) {
	s, _ := identityStore(t)
	ctx := context.Background()
	u, err := s.CreateUser(ctx, "ana@example.com", RoleAdmin, "hash")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateSession(ctx, u.ID, "session-hash", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := s.LoginFailed(ctx, "ana@example.com"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetPassword(ctx, "ana@example.com", "hash2"); err != nil {
		t.Fatal(err)
	}
	code, err := s.CreateEnrollCode(ctx, "code-hash", "mdm", 0, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeEnrollCode(ctx, code.ID); err != nil {
		t.Fatal(err)
	}

	got, err := s.ListAudit(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var actions []string
	for _, e := range got {
		actions = append(actions, e.Action)
	}
	want := []string{"enroll_code.revoke", "enroll_code.create", "user.password_reset", "auth.login_failed", "auth.login", "user.create"}
	if !slices.Equal(actions, want) {
		t.Fatalf("actions %v, want %v", actions, want)
	}
	if got[4].UserEmail != "ana@example.com" || got[3].UserEmail != "" || got[3].Details["email"] != "ana@example.com" || got[5].Details["role"] != RoleAdmin {
		t.Errorf("entries %+v", got)
	}
	if got[1].Details["label"] != "mdm" {
		t.Errorf("enroll code details %v", got[1].Details)
	}
	// an action by a user whose account was deleted later is not shown as the server's
	if _, err := s.db.Exec(ctx, `DELETE FROM user_sessions; DELETE FROM users`); err != nil {
		t.Fatal(err)
	}
	after, _ := s.ListAudit(ctx, 0, 0)
	if !after[4].UserDeleted || after[4].UserEmail != "" || after[3].UserDeleted {
		t.Errorf("deleted user: %+v %+v", after[4], after[3])
	}
	// paging: the next page starts after the oldest entry of the first
	page, _ := s.ListAudit(ctx, 2, 0)
	next, _ := s.ListAudit(ctx, 2, page[1].ID)
	if len(page) != 2 || len(next) != 2 || next[0].Action != "user.password_reset" {
		t.Errorf("pages %+v %+v", page, next)
	}
}

// TestRetention: old raw events are deleted while the daily totals stay, and
// imported events older than the window are refused, so nothing is counted twice.
func TestRetention(t *testing.T) {
	s, dev, _ := ingestStore(t, "UTC")
	ctx := context.Background()
	now := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	s.RawRetention = 90 * 24 * time.Hour

	old := usage("old", "s1", now.AddDate(0, 0, -100), "claude-sonnet-4-6", event.Tokens{Input: 100})
	recent := usage("new", "s1", now.AddDate(0, 0, -5), "claude-sonnet-4-6", event.Tokens{Input: 50})
	if _, err := s.Ingest(ctx, dev, []event.UsageEvent{old, recent}); err != nil {
		t.Fatal(err)
	}
	var dailyBefore int64
	_ = s.db.QueryRow(ctx, `SELECT sum(input_tokens) FROM usage_daily`).Scan(&dailyBefore)

	n, err := s.DeleteOldEvents(ctx)
	if err != nil || n != 1 {
		t.Fatalf("deleted %d %v", n, err)
	}
	var left []string
	rows, _ := s.db.Query(ctx, `SELECT event_id FROM usage_events`)
	for rows.Next() {
		var id string
		_ = rows.Scan(&id)
		left = append(left, id)
	}
	var dailyAfter int64
	_ = s.db.QueryRow(ctx, `SELECT sum(input_tokens) FROM usage_daily`).Scan(&dailyAfter)
	if !slices.Equal(left, []string{recent.EventID}) || dailyAfter != dailyBefore || dailyBefore != 150 {
		t.Errorf("left %v, daily %d -> %d", left, dailyBefore, dailyAfter)
	}

	imported := event.ImportedEvent{UsageEvent: old, Actor: event.Actor{Email: "a@example.com"}}
	imported.Source, imported.Origin, imported.Granularity = event.SourceAnthropicAPI, event.OriginAPI, event.GranularityDaily
	imported.EventID = event.AggregateID(event.SourceAnthropicAPI, "a@example.com", imported.OccurredAt, imported.Model)
	res, err := s.IngestImported(ctx, []event.ImportedEvent{imported})
	if err != nil || res.Rejected != 1 || res.Accepted != 0 {
		t.Errorf("old import %+v %v", res, err)
	}
	if s.RetentionCutoff() != now.AddDate(0, 0, -90) {
		t.Errorf("cutoff %v", s.RetentionCutoff())
	}
	s.RawRetention = 0
	if !s.RetentionCutoff().IsZero() {
		t.Error("no retention still has a cutoff")
	}
}
