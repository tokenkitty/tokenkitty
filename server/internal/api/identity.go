package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

// IdentityStore is what the people, teams and actors endpoints need (D5).
type IdentityStore interface {
	ListPeople(ctx context.Context) ([]store.Person, error)
	CreatePerson(ctx context.Context, by string, in store.PersonInput) (store.Person, error)
	UpdatePerson(ctx context.Context, by, personID string, in store.PersonInput) (store.Person, error)
	DeletePerson(ctx context.Context, by, personID string) error
	ErasePerson(ctx context.Context, by, personID string, opts store.EraseOptions) (store.EraseResult, error)
	ListTeams(ctx context.Context) ([]store.Team, error)
	CreateTeam(ctx context.Context, by string, in store.TeamInput) (store.Team, error)
	UpdateTeam(ctx context.Context, by, teamID string, in store.TeamInput) (store.Team, error)
	DeleteTeam(ctx context.Context, by, teamID string) error
	ListActors(ctx context.Context, unassigned bool) ([]store.Actor, error)
	MapActor(ctx context.Context, by, actorID, personID string) (store.Actor, error)
}

const (
	maxIdentityBody = 8 << 10
	maxNameLen      = 200
	maxCostCenter   = 100
)

// optString is a JSON field that can be absent (set false), null or "" (set,
// clear) or a value. Absent fields are left unchanged by PATCH.
type optString struct {
	set   bool
	value string
}

func (o *optString) UnmarshalJSON(b []byte) error {
	o.set = true
	if string(b) == "null" {
		return nil
	}
	return json.Unmarshal(b, &o.value)
}

func (o optString) ptr() *string {
	if !o.set {
		return nil
	}
	v := strings.TrimSpace(o.value)
	return &v
}

type personRequest struct {
	DisplayName  optString `json:"display_name"`
	PrimaryEmail optString `json:"primary_email"`
	TeamID       optString `json:"team_id"`
	Active       *bool     `json:"active"`
}

type teamRequest struct {
	Name       optString `json:"name"`
	CostCenter optString `json:"cost_center"`
}

func orNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

type personJSON struct {
	ID           string  `json:"id"`
	DisplayName  string  `json:"display_name"`
	PrimaryEmail *string `json:"primary_email"`
	TeamID       *string `json:"team_id"`
	TeamName     *string `json:"team_name"`
	Active       bool    `json:"active"`
	Actors       int     `json:"actors"`
}

func toPersonJSON(p store.Person) personJSON {
	return personJSON{ID: p.ID, DisplayName: p.DisplayName, PrimaryEmail: orNil(p.PrimaryEmail), TeamID: orNil(p.TeamID),
		TeamName: orNil(p.TeamName), Active: p.Active, Actors: p.Actors}
}

type teamJSON struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	CostCenter *string `json:"cost_center"`
	People     int     `json:"people"`
}

func toTeamJSON(t store.Team) teamJSON {
	return teamJSON{ID: t.ID, Name: t.Name, CostCenter: orNil(t.CostCenter), People: t.People}
}

type actorJSON struct {
	ID                  string  `json:"id"`
	Kind                string  `json:"kind"`
	Value               string  `json:"value"`
	PersonID            *string `json:"person_id"`
	PersonName          *string `json:"person_name"`
	DeviceOS            *string `json:"device_os"`
	FirstSeenAt         string  `json:"first_seen_at"`
	LastUsedOn          *string `json:"last_used_on"`
	PossibleDoubleCount bool    `json:"possible_double_count"`
}

func toActorJSON(a store.Actor) actorJSON {
	return actorJSON{ID: a.ID, Kind: a.Kind, Value: a.Value, PersonID: orNil(a.PersonID), PersonName: orNil(a.PersonName),
		DeviceOS: orNil(a.DeviceOS), FirstSeenAt: a.FirstSeenAt.UTC().Format(time.RFC3339), LastUsedOn: orNil(a.LastUsedOn),
		PossibleDoubleCount: a.PossibleDoubleCount}
}

// validName checks a display or team name: required when set, short, no control characters.
func validName(s *string, max int) bool {
	if s == nil {
		return true
	}
	if *s == "" || len(*s) > max {
		return false
	}
	for _, r := range *s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// personInput validates a create (create true) or change request.
func personInput(req personRequest, create bool) (in store.PersonInput, field, problem string) {
	in.DisplayName = req.DisplayName.ptr()
	if create && in.DisplayName == nil {
		return in, "display_name", "is required"
	}
	if !validName(in.DisplayName, maxNameLen) {
		return in, "display_name", "must be 1 to 200 characters"
	}
	if e := req.PrimaryEmail.ptr(); e != nil && *e != "" {
		email, ok := normalizeEmail(*e)
		if !ok {
			return in, "primary_email", "is not an email address"
		}
		in.PrimaryEmail = &email
	} else {
		in.PrimaryEmail = e
	}
	if t := req.TeamID.ptr(); t != nil && *t != "" && !uuidRe.MatchString(*t) {
		return in, "team_id", "must be a team id"
	}
	in.TeamID = req.TeamID.ptr()
	in.Active = req.Active
	return in, "", ""
}

func teamInput(req teamRequest, create bool) (in store.TeamInput, field, problem string) {
	in.Name = req.Name.ptr()
	if create && in.Name == nil {
		return in, "name", "is required"
	}
	if !validName(in.Name, 100) {
		return in, "name", "must be 1 to 100 characters"
	}
	in.CostCenter = req.CostCenter.ptr()
	if in.CostCenter != nil && len(*in.CostCenter) > maxCostCenter {
		return in, "cost_center", "must be at most 100 characters"
	}
	return in, "", ""
}

// identityFailed writes the response for a store error.
func identityFailed(o Options, w http.ResponseWriter, err error, conflict string) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, http.StatusNotFound, "not_found", "no such item")
	case errors.Is(err, store.ErrExists):
		writeError(w, http.StatusConflict, "conflict", conflict)
	case errors.Is(err, store.ErrNoTeam):
		writeFieldError(w, "team_id", "no such team")
	case errors.Is(err, store.ErrNoPerson):
		writeFieldError(w, "person_id", "no such person")
	case errors.Is(err, store.ErrConfirmName):
		writeFieldError(w, "confirm_name", "does not match the person's name")
	default:
		o.Logger.Error("identity change failed", "err", err)
		writeError(w, http.StatusInternalServerError, "internal", "the change failed")
	}
}

// pathID returns the {id} path value, or writes 404 when it is not a uuid.
func pathID(w http.ResponseWriter, r *http.Request) (string, bool) {
	v := r.PathValue("id")
	if !uuidRe.MatchString(v) {
		writeError(w, http.StatusNotFound, "not_found", "no such item")
		return "", false
	}
	return v, true
}

func mountIdentity(mux *http.ServeMux, o Options) {
	admin := func(h http.HandlerFunc) http.HandlerFunc { return requireUser(o, h, store.RoleAdmin) }
	by := func(r *http.Request) string { return userFrom(r.Context()).ID }

	mux.HandleFunc("GET /api/v1/people", admin(func(w http.ResponseWriter, r *http.Request) {
		people, err := o.Identity.ListPeople(r.Context())
		if err != nil {
			identityFailed(o, w, err, "")
			return
		}
		out := make([]personJSON, 0, len(people))
		for _, p := range people {
			out = append(out, toPersonJSON(p))
		}
		writeJSON(w, http.StatusOK, map[string]any{"people": out})
	}))
	mux.HandleFunc("POST /api/v1/people", admin(func(w http.ResponseWriter, r *http.Request) {
		var req personRequest
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		in, field, problem := personInput(req, true)
		if field != "" {
			writeFieldError(w, field, problem)
			return
		}
		p, err := o.Identity.CreatePerson(r.Context(), by(r), in)
		if err != nil {
			identityFailed(o, w, err, "a person with this email already exists")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"person": toPersonJSON(p)})
	}))
	mux.HandleFunc("PATCH /api/v1/people/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		personID, ok := pathID(w, r)
		if !ok {
			return
		}
		var req personRequest
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		in, field, problem := personInput(req, false)
		if field != "" {
			writeFieldError(w, field, problem)
			return
		}
		p, err := o.Identity.UpdatePerson(r.Context(), by(r), personID, in)
		if err != nil {
			identityFailed(o, w, err, "a person with this email already exists")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"person": toPersonJSON(p)})
	}))
	mux.HandleFunc("DELETE /api/v1/people/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		personID, ok := pathID(w, r)
		if !ok {
			return
		}
		if err := o.Identity.DeletePerson(r.Context(), by(r), personID); err != nil {
			identityFailed(o, w, err, "")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	// Erase is deliberate: the body must carry the person's name (D73).
	mux.HandleFunc("POST /api/v1/people/{id}/erase", admin(func(w http.ResponseWriter, r *http.Request) {
		personID, ok := pathID(w, r)
		if !ok {
			return
		}
		var req struct {
			ConfirmName  string `json:"confirm_name"`
			RemoveTotals bool   `json:"remove_totals"`
		}
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		res, err := o.Identity.ErasePerson(r.Context(), by(r), personID, store.EraseOptions{ConfirmName: req.ConfirmName, RemoveTotals: req.RemoveTotals})
		if err != nil {
			identityFailed(o, w, err, "")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"erased": res})
	}))

	mux.HandleFunc("GET /api/v1/teams", admin(func(w http.ResponseWriter, r *http.Request) {
		teams, err := o.Identity.ListTeams(r.Context())
		if err != nil {
			identityFailed(o, w, err, "")
			return
		}
		out := make([]teamJSON, 0, len(teams))
		for _, t := range teams {
			out = append(out, toTeamJSON(t))
		}
		writeJSON(w, http.StatusOK, map[string]any{"teams": out})
	}))
	mux.HandleFunc("POST /api/v1/teams", admin(func(w http.ResponseWriter, r *http.Request) {
		var req teamRequest
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		in, field, problem := teamInput(req, true)
		if field != "" {
			writeFieldError(w, field, problem)
			return
		}
		t, err := o.Identity.CreateTeam(r.Context(), by(r), in)
		if err != nil {
			identityFailed(o, w, err, "a team with this name already exists")
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"team": toTeamJSON(t)})
	}))
	mux.HandleFunc("PATCH /api/v1/teams/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		teamID, ok := pathID(w, r)
		if !ok {
			return
		}
		var req teamRequest
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		in, field, problem := teamInput(req, false)
		if field != "" {
			writeFieldError(w, field, problem)
			return
		}
		t, err := o.Identity.UpdateTeam(r.Context(), by(r), teamID, in)
		if err != nil {
			identityFailed(o, w, err, "a team with this name already exists")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"team": toTeamJSON(t)})
	}))
	mux.HandleFunc("DELETE /api/v1/teams/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		teamID, ok := pathID(w, r)
		if !ok {
			return
		}
		if err := o.Identity.DeleteTeam(r.Context(), by(r), teamID); err != nil {
			identityFailed(o, w, err, "")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	mux.HandleFunc("GET /api/v1/actors", admin(func(w http.ResponseWriter, r *http.Request) {
		unassigned := false
		switch r.URL.Query().Get("unassigned") {
		case "", "false":
		case "true":
			unassigned = true
		default:
			writeFieldError(w, "unassigned", "must be true or false")
			return
		}
		actors, err := o.Identity.ListActors(r.Context(), unassigned)
		if err != nil {
			identityFailed(o, w, err, "")
			return
		}
		out := make([]actorJSON, 0, len(actors))
		for _, a := range actors {
			out = append(out, toActorJSON(a))
		}
		writeJSON(w, http.StatusOK, map[string]any{"actors": out})
	}))
	mux.HandleFunc("PATCH /api/v1/actors/{id}", admin(func(w http.ResponseWriter, r *http.Request) {
		actorID, ok := pathID(w, r)
		if !ok {
			return
		}
		var req struct {
			PersonID optString `json:"person_id"`
		}
		if !decodeStrict(w, r, maxIdentityBody, &req) {
			return
		}
		if !req.PersonID.set {
			writeFieldError(w, "person_id", "is required (null unassigns the actor)")
			return
		}
		personID := strings.TrimSpace(req.PersonID.value)
		if personID != "" && !uuidRe.MatchString(personID) {
			writeFieldError(w, "person_id", "must be a person id or null")
			return
		}
		a, err := o.Identity.MapActor(r.Context(), by(r), actorID, personID)
		if err != nil {
			identityFailed(o, w, err, "")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"actor": toActorJSON(a)})
	}))
}
