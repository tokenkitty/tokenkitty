package api

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tokenkitty/tokenkitty/server/internal/auth"
	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

const (
	personX = "0192f0c4-0000-7000-8000-0000000000b1"
	teamX   = "0192f0c4-0000-7000-8000-0000000000b2"
	actorX  = "0192f0c4-0000-7000-8000-0000000000b3"
)

// fakeIdentity records the last input and returns err when set.
type fakeIdentity struct {
	person   store.PersonInput
	team     store.TeamInput
	by, id   string
	mapped   *string
	unassign bool
	erase    store.EraseOptions
	err      error
}

func (f *fakeIdentity) ListPeople(context.Context) ([]store.Person, error) {
	return []store.Person{{ID: personX, DisplayName: "Ana", TeamID: teamX, TeamName: "Platform", Active: true, Actors: 2}}, f.err
}
func (f *fakeIdentity) CreatePerson(_ context.Context, by string, in store.PersonInput) (store.Person, error) {
	f.by, f.person = by, in
	return store.Person{ID: personX, DisplayName: *in.DisplayName, Active: true}, f.err
}
func (f *fakeIdentity) UpdatePerson(_ context.Context, by, id string, in store.PersonInput) (store.Person, error) {
	f.by, f.id, f.person = by, id, in
	return store.Person{ID: id, DisplayName: "Ana"}, f.err
}
func (f *fakeIdentity) DeletePerson(_ context.Context, by, id string) error {
	f.by, f.id = by, id
	return f.err
}
func (f *fakeIdentity) ErasePerson(_ context.Context, by, id string, opts store.EraseOptions) (store.EraseResult, error) {
	f.by, f.id, f.erase = by, id, opts
	return store.EraseResult{Events: 12, Sessions: 3, Actors: 2, RemovedTotals: opts.RemoveTotals}, f.err
}
func (f *fakeIdentity) ListTeams(context.Context) ([]store.Team, error) {
	return []store.Team{{ID: teamX, Name: "Platform", People: 1}}, f.err
}
func (f *fakeIdentity) CreateTeam(_ context.Context, by string, in store.TeamInput) (store.Team, error) {
	f.by, f.team = by, in
	return store.Team{ID: teamX, Name: *in.Name}, f.err
}
func (f *fakeIdentity) UpdateTeam(_ context.Context, by, id string, in store.TeamInput) (store.Team, error) {
	f.by, f.id, f.team = by, id, in
	return store.Team{ID: id, Name: "Platform"}, f.err
}
func (f *fakeIdentity) DeleteTeam(_ context.Context, by, id string) error {
	f.by, f.id = by, id
	return f.err
}
func (f *fakeIdentity) ListActors(_ context.Context, unassigned bool) ([]store.Actor, error) {
	f.unassign = unassigned
	return []store.Actor{{ID: actorX, Kind: "api_key", Value: "key-7", FirstSeenAt: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), PossibleDoubleCount: true}}, f.err
}
func (f *fakeIdentity) MapActor(_ context.Context, by, actorID, personID string) (store.Actor, error) {
	f.by, f.id, f.mapped = by, actorID, &personID
	return store.Actor{ID: actorID, Kind: "api_key", Value: "key-7", PersonID: personID}, f.err
}

func identityHandler(f *fakeIdentity) http.Handler {
	u := newFakeUsers()
	u.sessions[auth.Hash(adminToken)] = "admin@example.com"
	u.sessions[auth.Hash(selfToken)] = "dev@example.com"
	u.sessions[auth.Hash("tk_ses_viewer")] = "oidc@example.com"
	return NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil }, Users: u, Identity: f})
}

func send(h http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	req := localRequest(method, path, strings.NewReader(body))
	if token != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: token})
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestIdentityAdminOnly(t *testing.T) {
	h := identityHandler(&fakeIdentity{})
	for _, p := range []string{"/api/v1/people", "/api/v1/teams", "/api/v1/actors"} {
		if rec := send(h, "", "GET", p, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s signed out: %d", p, rec.Code)
		}
		for _, tok := range []string{"tk_ses_viewer", selfToken} {
			if rec := send(h, tok, "GET", p, ""); rec.Code != http.StatusForbidden {
				t.Errorf("%s as %s: %d", p, tok, rec.Code)
			}
		}
		if rec := send(h, adminToken, "GET", p, ""); rec.Code != http.StatusOK {
			t.Errorf("%s as admin: %d %s", p, rec.Code, rec.Body)
		}
	}
}

func TestPeopleEndpoints(t *testing.T) {
	cases := []struct {
		name, method, path, body string
		status                   int
		check                    func(t *testing.T, f *fakeIdentity)
	}{
		{"create", "POST", "/api/v1/people", `{"display_name":" Ana ","primary_email":" Ana@Example.com ","team_id":"` + teamX + `"}`, 201,
			func(t *testing.T, f *fakeIdentity) {
				if *f.person.DisplayName != "Ana" || *f.person.PrimaryEmail != "ana@example.com" || *f.person.TeamID != teamX || f.by != "u1" {
					t.Errorf("input %+v by %s", f.person, f.by)
				}
			}},
		{"create without a name", "POST", "/api/v1/people", `{"primary_email":"a@example.com"}`, 400, nil},
		{"create with a blank name", "POST", "/api/v1/people", `{"display_name":"  "}`, 400, nil},
		{"bad email", "POST", "/api/v1/people", `{"display_name":"Ana","primary_email":"ana"}`, 400, nil},
		{"bad team id", "POST", "/api/v1/people", `{"display_name":"Ana","team_id":"platform"}`, 400, nil},
		{"unknown field", "POST", "/api/v1/people", `{"display_name":"Ana","role":"admin"}`, 400, nil},
		{"change leaves absent fields alone", "PATCH", "/api/v1/people/" + personX, `{"active":false}`, 200,
			func(t *testing.T, f *fakeIdentity) {
				if f.person.DisplayName != nil || f.person.TeamID != nil || f.person.PrimaryEmail != nil || f.person.Active == nil || *f.person.Active || f.id != personX {
					t.Errorf("input %+v", f.person)
				}
			}},
		{"null and empty clear", "PATCH", "/api/v1/people/" + personX, `{"team_id":null,"primary_email":""}`, 200,
			func(t *testing.T, f *fakeIdentity) {
				if f.person.TeamID == nil || *f.person.TeamID != "" || f.person.PrimaryEmail == nil || *f.person.PrimaryEmail != "" {
					t.Errorf("input %+v", f.person)
				}
			}},
		{"bad path id", "PATCH", "/api/v1/people/not-a-uuid", `{}`, 404, nil},
		{"delete", "DELETE", "/api/v1/people/" + personX, ``, 204, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeIdentity{}
			rec := send(identityHandler(f), adminToken, tc.method, tc.path, tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
			if tc.check != nil {
				tc.check(t, f)
			}
		})
	}
}

func TestErasePerson(t *testing.T) {
	cases := []struct {
		name, path, body string
		status           int
		wantOpts         *store.EraseOptions // nil: the store must not be called
	}{
		{"erase", "/api/v1/people/" + personX + "/erase", `{"confirm_name":"Ana"}`, 200, &store.EraseOptions{ConfirmName: "Ana"}},
		{"erase and remove totals", "/api/v1/people/" + personX + "/erase", `{"confirm_name":"Ana","remove_totals":true}`, 200, &store.EraseOptions{ConfirmName: "Ana", RemoveTotals: true}},
		{"no body", "/api/v1/people/" + personX + "/erase", ``, 400, nil},
		{"unknown field", "/api/v1/people/" + personX + "/erase", `{"confirm_name":"Ana","everything":true}`, 400, nil},
		{"bad path id", "/api/v1/people/not-a-uuid/erase", `{"confirm_name":"Ana"}`, 404, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeIdentity{}
			rec := send(identityHandler(f), adminToken, "POST", tc.path, tc.body)
			if rec.Code != tc.status {
				t.Fatalf("status %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
			if tc.wantOpts == nil {
				if f.id != "" {
					t.Errorf("the store was called for %s", f.id)
				}
				return
			}
			if f.erase != *tc.wantOpts || f.id != personX || f.by != "u1" {
				t.Errorf("store got %+v for %s by %s", f.erase, f.id, f.by)
			}
			if !strings.Contains(rec.Body.String(), `"events":12`) || !strings.Contains(rec.Body.String(), `"erased"`) {
				t.Errorf("body %s", rec.Body)
			}
		})
	}

	// only admins: a signed-out visitor, a viewer and a self-service user are refused, and nothing is erased
	for _, tok := range []string{"", "tk_ses_viewer", selfToken} {
		f := &fakeIdentity{}
		rec := send(identityHandler(f), tok, "POST", "/api/v1/people/"+personX+"/erase", `{"confirm_name":"Ana"}`)
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden || f.id != "" {
			t.Errorf("token %q: %d, store called with %q", tok, rec.Code, f.id)
		}
	}
}

func TestIdentityStoreErrors(t *testing.T) {
	cases := []struct {
		err          error
		method, path string
		body         string
		status       int
		code         string
	}{
		{store.ErrExists, "POST", "/api/v1/people", `{"display_name":"Ana","primary_email":"a@example.com"}`, 409, "conflict"},
		{store.ErrNoTeam, "PATCH", "/api/v1/people/" + personX, `{"team_id":"` + teamX + `"}`, 400, "invalid_field"},
		{store.ErrNotFound, "DELETE", "/api/v1/teams/" + teamX, ``, 404, "not_found"},
		{store.ErrExists, "POST", "/api/v1/teams", `{"name":"Platform"}`, 409, "conflict"},
		{store.ErrNoPerson, "PATCH", "/api/v1/actors/" + actorX, `{"person_id":"` + personX + `"}`, 400, "invalid_field"},
		{store.ErrNotFound, "POST", "/api/v1/people/" + personX + "/erase", `{"confirm_name":"Ana"}`, 404, "not_found"},
		{store.ErrConfirmName, "POST", "/api/v1/people/" + personX + "/erase", `{"confirm_name":"Anna"}`, 400, "invalid_field"},
	}
	for _, tc := range cases {
		rec := send(identityHandler(&fakeIdentity{err: tc.err}), adminToken, tc.method, tc.path, tc.body)
		if rec.Code != tc.status || !strings.Contains(rec.Body.String(), `"code":"`+tc.code+`"`) {
			t.Errorf("%v on %s %s: %d %s", tc.err, tc.method, tc.path, rec.Code, rec.Body)
		}
	}
}

func TestTeamEndpoints(t *testing.T) {
	f := &fakeIdentity{}
	h := identityHandler(f)
	if rec := send(h, adminToken, "POST", "/api/v1/teams", `{"name":" Platform ","cost_center":"CC-1"}`); rec.Code != 201 || *f.team.Name != "Platform" {
		t.Errorf("create: %d %+v", rec.Code, f.team)
	}
	for _, body := range []string{`{}`, `{"name":""}`, `{"name":"` + strings.Repeat("a", 101) + `"}`, `{"name":"x","cost_center":"` + strings.Repeat("a", 101) + `"}`} {
		if rec := send(h, adminToken, "POST", "/api/v1/teams", body); rec.Code != 400 {
			t.Errorf("create %s: %d", body, rec.Code)
		}
	}
	if rec := send(h, adminToken, "PATCH", "/api/v1/teams/"+teamX, `{"cost_center":null}`); rec.Code != 200 || f.team.Name != nil || *f.team.CostCenter != "" {
		t.Errorf("clear cost center: %d %+v", rec.Code, f.team)
	}
}

func TestActorEndpoints(t *testing.T) {
	f := &fakeIdentity{}
	h := identityHandler(f)
	rec := send(h, adminToken, "GET", "/api/v1/actors?unassigned=true", "")
	if rec.Code != 200 || !f.unassign || !strings.Contains(rec.Body.String(), `"possible_double_count":true`) || !strings.Contains(rec.Body.String(), `"person_id":null`) {
		t.Errorf("list: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, adminToken, "GET", "/api/v1/actors?unassigned=maybe", ""); rec.Code != 400 {
		t.Errorf("bad filter: %d", rec.Code)
	}

	cases := []struct {
		body   string
		status int
		mapped string // "-" means MapActor was not called
	}{
		{`{"person_id":"` + personX + `"}`, 200, personX},
		{`{"person_id":null}`, 200, ""},
		{`{}`, 400, "-"},
		{`{"person_id":"bob"}`, 400, "-"},
	}
	for _, tc := range cases {
		f.mapped = nil
		rec := send(h, adminToken, "PATCH", "/api/v1/actors/"+actorX, tc.body)
		got := "-"
		if f.mapped != nil {
			got = *f.mapped
		}
		if rec.Code != tc.status || got != tc.mapped {
			t.Errorf("%s: %d, mapped %q, want %d %q", tc.body, rec.Code, got, tc.status, tc.mapped)
		}
	}
}

type fakeOrg struct {
	info store.OrgInfo
	tz   string
	by   string
	err  error
	res  store.TZChange
}

func (f *fakeOrg) OrgInfo(context.Context) (store.OrgInfo, error) { return f.info, nil }
func (f *fakeOrg) SetReportingTZ(_ context.Context, by, tz string) (store.TZChange, error) {
	f.by, f.tz = by, tz
	if f.err != nil {
		return store.TZChange{}, f.err
	}
	f.info.ReportingTZ = tz
	return f.res, nil
}

func TestOrgEndpoints(t *testing.T) {
	from := time.Date(2026, 6, 5, 0, 0, 0, 0, time.UTC)
	f := &fakeOrg{info: store.OrgInfo{Name: "Acme", ReportingTZ: "UTC"}, res: store.TZChange{Changed: true, RebuiltFrom: &from, DaysRebuilt: 42}}
	u := newFakeUsers()
	u.sessions[auth.Hash(adminToken)] = "admin@example.com"
	u.sessions[auth.Hash("tk_ses_viewer")] = "oidc@example.com"
	h := NewHandler(Options{Logger: slog.New(slog.DiscardHandler), Ready: func(context.Context) error { return nil }, Users: u, Org: f})

	if rec := send(h, adminToken, "GET", "/api/v1/org", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"rollup_rebuilt_from":null`) {
		t.Errorf("get: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, "tk_ses_viewer", "PATCH", "/api/v1/org", `{"reporting_tz":"Asia/Tokyo"}`); rec.Code != 403 {
		t.Errorf("viewer: %d", rec.Code)
	}
	rec := send(h, adminToken, "PATCH", "/api/v1/org", `{"reporting_tz":"Asia/Tokyo"}`)
	if rec.Code != 200 || f.tz != "Asia/Tokyo" || f.by != "u1" ||
		!strings.Contains(rec.Body.String(), `"rebuilt_from":"2026-06-05"`) || !strings.Contains(rec.Body.String(), `"rows":42`) {
		t.Errorf("patch: %d %s", rec.Code, rec.Body)
	}
	if rec := send(h, adminToken, "PATCH", "/api/v1/org", `{}`); rec.Code != 400 {
		t.Errorf("missing field: %d", rec.Code)
	}
	f.err = store.ErrBadTimeZone
	if rec := send(h, adminToken, "PATCH", "/api/v1/org", `{"reporting_tz":"Mars/Olympus"}`); rec.Code != 400 || !strings.Contains(rec.Body.String(), "reporting_tz") {
		t.Errorf("bad zone: %d %s", rec.Code, rec.Body)
	}
}
