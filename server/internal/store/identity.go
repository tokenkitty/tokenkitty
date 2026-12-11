package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

// Person is someone whose usage is reported. Their actors carry the usage;
// their team is resolved at query time (D5).
type Person struct {
	ID           string
	DisplayName  string
	PrimaryEmail string // "" when not set
	TeamID       string // "" when in no team
	TeamName     string
	Active       bool
	Actors       int
}

// Team groups people.
type Team struct {
	ID         string
	Name       string
	CostCenter string
	People     int
}

// Actor is one identifier seen in usage: a device, an email, a vendor user,
// an API key or a GitHub login (D5).
type Actor struct {
	ID          string
	Kind        string
	Value       string
	PersonID    string // "" when unassigned
	PersonName  string
	DeviceOS    string // for device actors
	FirstSeenAt time.Time
	LastUsedOn  string // last day with usage, YYYY-MM-DD; "" when none
	// PossibleDoubleCount marks an unassigned actor with vendor-API usage on a
	// tool and day where a mapped person also has local usage: it may be the
	// same spend, counted twice until the actor is mapped (D13).
	PossibleDoubleCount bool
}

// PersonInput creates a person, or changes one: nil fields are left as they
// are; "" clears the email or team.
type PersonInput struct {
	DisplayName  *string
	PrimaryEmail *string
	TeamID       *string
	Active       *bool
}

// TeamInput creates a team, or changes one: nil fields are left as they are.
type TeamInput struct {
	Name       *string
	CostCenter *string
}

func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func isForeignKey(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23503"
}

// audit records an admin change in the audit log.
func audit(ctx context.Context, tx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, userID, action string, details map[string]any) error {
	b, err := json.Marshal(details)
	if err != nil {
		return err
	}
	var user *string
	if userID != "" {
		user = &userID
	}
	_, err = tx.Exec(ctx, `INSERT INTO audit_log (user_id, action, details) VALUES ($1, $2, $3)`, user, action, b)
	return err
}

// ListPeople returns every person, by name.
func (s *Store) ListPeople(ctx context.Context) ([]Person, error) {
	rows, err := s.db.Query(ctx, `
		SELECT p.id::text, p.display_name, coalesce(p.primary_email, ''), coalesce(p.team_id::text, ''), coalesce(t.name, ''), p.active,
		       (SELECT count(*) FROM actors a WHERE a.person_id = p.id)
		FROM people p LEFT JOIN teams t ON t.id = p.team_id
		WHERE p.org_id = $1
		ORDER BY lower(p.display_name), p.id`, s.orgID)
	if err != nil {
		return nil, fmt.Errorf("list people: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Person, error) {
		var p Person
		err := r.Scan(&p.ID, &p.DisplayName, &p.PrimaryEmail, &p.TeamID, &p.TeamName, &p.Active, &p.Actors)
		return p, err
	})
}

func (s *Store) person(ctx context.Context, q pgx.Tx, personID string) (Person, error) {
	var p Person
	err := q.QueryRow(ctx, `
		SELECT p.id::text, p.display_name, coalesce(p.primary_email, ''), coalesce(p.team_id::text, ''), coalesce(t.name, ''), p.active,
		       (SELECT count(*) FROM actors a WHERE a.person_id = p.id)
		FROM people p LEFT JOIN teams t ON t.id = p.team_id
		WHERE p.org_id = $1 AND p.id::text = $2`, s.orgID, personID).
		Scan(&p.ID, &p.DisplayName, &p.PrimaryEmail, &p.TeamID, &p.TeamName, &p.Active, &p.Actors)
	if errors.Is(err, pgx.ErrNoRows) {
		return Person{}, ErrNotFound
	}
	return p, err
}

// teamRef checks that teamID ("" for none) is a team of this org.
func (s *Store) teamRef(ctx context.Context, tx pgx.Tx, teamID string) (*string, error) {
	if teamID == "" {
		return nil, nil
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM teams WHERE org_id = $1 AND id::text = $2)`, s.orgID, teamID).Scan(&ok); err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrNoTeam
	}
	return &teamID, nil
}

// ErrNoTeam means a person was given a team that does not exist.
var ErrNoTeam = errors.New("no such team")

// ErrNoPerson means an actor was mapped to a person that does not exist.
var ErrNoPerson = errors.New("no such person")

func emptyToNil(s *string) *string {
	if s == nil || strings.TrimSpace(*s) == "" {
		return nil
	}
	v := strings.TrimSpace(*s)
	return &v
}

// CreatePerson adds a person. The email must be lowercase; ErrExists means
// another person has it.
func (s *Store) CreatePerson(ctx context.Context, by string, in PersonInput) (Person, error) {
	var out Person
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		team := ""
		if in.TeamID != nil {
			team = *in.TeamID
		}
		teamID, err := s.teamRef(ctx, tx, team)
		if err != nil {
			return err
		}
		active := true
		if in.Active != nil {
			active = *in.Active
		}
		personID := id.New()
		if _, err := tx.Exec(ctx, `INSERT INTO people (id, org_id, display_name, primary_email, team_id, active) VALUES ($1, $2, $3, $4, $5, $6)`,
			personID, s.orgID, strings.TrimSpace(*in.DisplayName), emptyToNil(in.PrimaryEmail), teamID, active); err != nil {
			if isUnique(err) {
				return ErrExists
			}
			return err
		}
		if err := audit(ctx, tx, by, "person.create", map[string]any{"person_id": personID}); err != nil {
			return err
		}
		out, err = s.person(ctx, tx, personID)
		return err
	})
	return out, err
}

// UpdatePerson changes a person. ErrNotFound means there is no such person.
func (s *Store) UpdatePerson(ctx context.Context, by, personID string, in PersonInput) (Person, error) {
	var out Person
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := s.person(ctx, tx, personID); err != nil {
			return err
		}
		changed := []string{}
		set := func(col string, v any) error {
			_, err := tx.Exec(ctx, `UPDATE people SET `+col+` = $3 WHERE org_id = $1 AND id::text = $2`, s.orgID, personID, v)
			changed = append(changed, col)
			return err
		}
		if in.DisplayName != nil {
			if err := set("display_name", strings.TrimSpace(*in.DisplayName)); err != nil {
				return err
			}
		}
		if in.PrimaryEmail != nil {
			if err := set("primary_email", emptyToNil(in.PrimaryEmail)); err != nil {
				if isUnique(err) {
					return ErrExists
				}
				return err
			}
		}
		if in.TeamID != nil {
			teamID, err := s.teamRef(ctx, tx, *in.TeamID)
			if err != nil {
				return err
			}
			if err := set("team_id", teamID); err != nil {
				return err
			}
		}
		if in.Active != nil {
			if err := set("active", *in.Active); err != nil {
				return err
			}
		}
		if err := audit(ctx, tx, by, "person.update", map[string]any{"person_id": personID, "fields": changed}); err != nil {
			return err
		}
		var err error
		out, err = s.person(ctx, tx, personID)
		return err
	})
	return out, err
}

// DeletePerson removes a person. Their actors become unassigned, so their
// usage stays in the totals under "Unassigned"; accounts linked to them are unlinked.
func (s *Store) DeletePerson(ctx context.Context, by, personID string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := s.person(ctx, tx, personID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `UPDATE actors SET person_id = NULL WHERE org_id = $1 AND person_id::text = $2`, s.orgID, personID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE users SET person_id = NULL WHERE person_id::text = $1`, personID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM people WHERE org_id = $1 AND id::text = $2`, s.orgID, personID); err != nil {
			return err
		}
		return audit(ctx, tx, by, "person.delete", map[string]any{"person_id": personID, "actors_unassigned": tag.RowsAffected()})
	})
}

// ListTeams returns every team, by name.
func (s *Store) ListTeams(ctx context.Context) ([]Team, error) {
	rows, err := s.db.Query(ctx, `
		SELECT t.id::text, t.name, coalesce(t.cost_center, ''), (SELECT count(*) FROM people p WHERE p.team_id = t.id)
		FROM teams t WHERE t.org_id = $1 ORDER BY lower(t.name), t.id`, s.orgID)
	if err != nil {
		return nil, fmt.Errorf("list teams: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Team, error) {
		var t Team
		err := r.Scan(&t.ID, &t.Name, &t.CostCenter, &t.People)
		return t, err
	})
}

func (s *Store) team(ctx context.Context, tx pgx.Tx, teamID string) (Team, error) {
	var t Team
	err := tx.QueryRow(ctx, `SELECT t.id::text, t.name, coalesce(t.cost_center, ''), (SELECT count(*) FROM people p WHERE p.team_id = t.id)
		FROM teams t WHERE t.org_id = $1 AND t.id::text = $2`, s.orgID, teamID).Scan(&t.ID, &t.Name, &t.CostCenter, &t.People)
	if errors.Is(err, pgx.ErrNoRows) {
		return Team{}, ErrNotFound
	}
	return t, err
}

// CreateTeam adds a team. ErrExists means the name is taken.
func (s *Store) CreateTeam(ctx context.Context, by string, in TeamInput) (Team, error) {
	var out Team
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		teamID := id.New()
		if _, err := tx.Exec(ctx, `INSERT INTO teams (id, org_id, name, cost_center) VALUES ($1, $2, $3, $4)`,
			teamID, s.orgID, strings.TrimSpace(*in.Name), emptyToNil(in.CostCenter)); err != nil {
			if isUnique(err) {
				return ErrExists
			}
			return err
		}
		if err := audit(ctx, tx, by, "team.create", map[string]any{"team_id": teamID}); err != nil {
			return err
		}
		var err error
		out, err = s.team(ctx, tx, teamID)
		return err
	})
	return out, err
}

// UpdateTeam renames a team or changes its cost center.
func (s *Store) UpdateTeam(ctx context.Context, by, teamID string, in TeamInput) (Team, error) {
	var out Team
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := s.team(ctx, tx, teamID); err != nil {
			return err
		}
		if in.Name != nil {
			if _, err := tx.Exec(ctx, `UPDATE teams SET name = $3 WHERE org_id = $1 AND id::text = $2`, s.orgID, teamID, strings.TrimSpace(*in.Name)); err != nil {
				if isUnique(err) {
					return ErrExists
				}
				return err
			}
		}
		if in.CostCenter != nil {
			if _, err := tx.Exec(ctx, `UPDATE teams SET cost_center = $3 WHERE org_id = $1 AND id::text = $2`, s.orgID, teamID, emptyToNil(in.CostCenter)); err != nil {
				return err
			}
		}
		if err := audit(ctx, tx, by, "team.update", map[string]any{"team_id": teamID}); err != nil {
			return err
		}
		var err error
		out, err = s.team(ctx, tx, teamID)
		return err
	})
	return out, err
}

// DeleteTeam removes a team; its people stay, in no team.
func (s *Store) DeleteTeam(ctx context.Context, by, teamID string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := s.team(ctx, tx, teamID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE people SET team_id = NULL WHERE org_id = $1 AND team_id::text = $2`, s.orgID, teamID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM teams WHERE org_id = $1 AND id::text = $2`, s.orgID, teamID); err != nil {
			return err
		}
		return audit(ctx, tx, by, "team.delete", map[string]any{"team_id": teamID})
	})
}

// actorColumns selects an Actor; $1 is the org.
const actorColumns = `
	a.id::text, a.kind, a.value, coalesce(a.person_id::text, ''), coalesce(p.display_name, ''), coalesce(d.os, ''), a.first_seen_at,
	coalesce((SELECT max(u.day)::text FROM usage_daily u WHERE u.org_id = a.org_id AND u.actor_id = a.id), ''),
	a.person_id IS NULL AND EXISTS (
		SELECT 1 FROM usage_daily api
		WHERE api.org_id = a.org_id AND api.actor_id = a.id AND api.origin = 'api'
		  AND EXISTS (
			SELECT 1 FROM usage_daily loc JOIN actors la ON la.id = loc.actor_id
			WHERE loc.org_id = api.org_id AND loc.day = api.day AND loc.tool = api.tool
			  AND loc.origin = 'local' AND la.person_id IS NOT NULL))`

const actorFrom = `
	FROM actors a
	LEFT JOIN people p ON p.id = a.person_id
	LEFT JOIN devices d ON a.kind = 'device' AND d.org_id = a.org_id AND d.id::text = a.value`

func scanActor(r pgx.Row) (Actor, error) {
	var a Actor
	err := r.Scan(&a.ID, &a.Kind, &a.Value, &a.PersonID, &a.PersonName, &a.DeviceOS, &a.FirstSeenAt, &a.LastUsedOn, &a.PossibleDoubleCount)
	return a, err
}

// ListActors returns actors, most recently used first; with unassigned, only
// those with no person. The anonymous actors that hold an erased person's cost
// rows (D73) are left out: there is nothing to map them to.
func (s *Store) ListActors(ctx context.Context, unassigned bool) ([]Actor, error) {
	rows, err := s.db.Query(ctx, `SELECT `+actorColumns+actorFrom+`
		WHERE a.org_id = $1 AND (NOT $2 OR a.person_id IS NULL) AND a.value NOT LIKE 'erased:%'
		ORDER BY 8 DESC, a.first_seen_at DESC, a.id`, s.orgID, unassigned)
	if err != nil {
		return nil, fmt.Errorf("list actors: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Actor, error) { return scanActor(r) })
}

// MapActor links an actor to a person, or unlinks it when personID is "".
// Reports change at once: people are resolved at query time (D5).
func (s *Store) MapActor(ctx context.Context, by, actorID, personID string) (Actor, error) {
	var out Actor
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		var person *string
		if personID != "" {
			if _, err := s.person(ctx, tx, personID); errors.Is(err, ErrNotFound) {
				return ErrNoPerson
			} else if err != nil {
				return err
			}
			person = &personID
		}
		tag, err := tx.Exec(ctx, `UPDATE actors SET person_id = $3 WHERE org_id = $1 AND id::text = $2`, s.orgID, actorID, person)
		if err != nil {
			if isForeignKey(err) {
				return ErrNoPerson
			}
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		if err := audit(ctx, tx, by, "actor.map", map[string]any{"actor_id": actorID, "person_id": person}); err != nil {
			return err
		}
		out, err = scanActor(tx.QueryRow(ctx, `SELECT `+actorColumns+actorFrom+` WHERE a.org_id = $1 AND a.id::text = $2`, s.orgID, actorID))
		return err
	})
	return out, err
}
