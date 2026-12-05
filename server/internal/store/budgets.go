package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/tokenkitty/tokenkitty/internal/id"
)

// Budget scopes and periods.
const (
	ScopeOrg    = "org"
	ScopeTeam   = "team"
	ScopePerson = "person"
	ScopeRepo   = "repo"

	PeriodDay   = "day"
	PeriodWeek  = "week" // ISO week, Monday to Sunday
	PeriodMonth = "month"
)

// DefaultThresholds are the percentages that alert, unless a budget sets its own.
var DefaultThresholds = []int{50, 80, 100}

// Budget caps the real cost (D55) of the org, a team, a person or a repo per
// day, ISO week or month, in the org's reporting time zone.
type Budget struct {
	ID         string
	Scope      string
	ScopeID    string // team or person id, or repo; "" for the org
	ScopeLabel string // the team's or person's name, the repo, or ""
	Period     string
	AmountUSD  string // "250.00"
	Thresholds []int
	Channels   []string // notification channel ids
	CreatedAt  time.Time
}

// BudgetInput creates a budget, or changes one: nil fields are left as they are.
type BudgetInput struct {
	Scope      *string
	ScopeID    *string
	Period     *string
	AmountUSD  *string
	Thresholds []int // nil keeps the current ones
	Channels   []string
}

// ErrNoScope means a budget names a team or person that does not exist.
var ErrNoScope = errors.New("no such team or person")

const budgetColumns = `b.id::text, b.scope, coalesce(b.scope_id, ''),
	coalesce(CASE b.scope WHEN 'team' THEN (SELECT t.name FROM teams t WHERE t.id::text = b.scope_id)
		WHEN 'person' THEN (SELECT p.display_name FROM people p WHERE p.id::text = b.scope_id)
		WHEN 'repo' THEN b.scope_id END, ''),
	b.period, b.amount_usd::text, b.thresholds, b.channels, b.created_at`

func scanBudget(r pgx.Row) (Budget, error) {
	var b Budget
	var channels []byte
	err := r.Scan(&b.ID, &b.Scope, &b.ScopeID, &b.ScopeLabel, &b.Period, &b.AmountUSD, &b.Thresholds, &channels, &b.CreatedAt)
	if err == nil {
		err = json.Unmarshal(channels, &b.Channels)
	}
	if b.Channels == nil {
		b.Channels = []string{}
	}
	return b, err
}

// ListBudgets returns every budget, oldest first.
func (s *Store) ListBudgets(ctx context.Context) ([]Budget, error) {
	rows, err := s.db.Query(ctx, `SELECT `+budgetColumns+` FROM budgets b WHERE b.org_id = $1 ORDER BY b.created_at, b.id`, s.orgID)
	if err != nil {
		return nil, fmt.Errorf("list budgets: %w", err)
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Budget, error) { return scanBudget(r) })
}

// GetBudget returns one budget, or ErrNotFound.
func (s *Store) GetBudget(ctx context.Context, budgetID string) (Budget, error) {
	b, err := scanBudget(s.db.QueryRow(ctx, `SELECT `+budgetColumns+` FROM budgets b WHERE b.org_id = $1 AND b.id::text = $2`, s.orgID, budgetID))
	if errors.Is(err, pgx.ErrNoRows) {
		return Budget{}, ErrNotFound
	}
	return b, err
}

// checkScope verifies that a team or person scope exists.
func (s *Store) checkScope(ctx context.Context, tx pgx.Tx, scope, scopeID string) error {
	var table string
	switch scope {
	case ScopeTeam:
		table = "teams"
	case ScopePerson:
		table = "people"
	default:
		return nil
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE org_id = $1 AND id::text = $2)`, s.orgID, scopeID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return ErrNoScope
	}
	return nil
}

// CreateBudget adds a budget. Inputs are validated by the caller; the store
// checks that a team or person scope exists.
func (s *Store) CreateBudget(ctx context.Context, by string, in BudgetInput) (Budget, error) {
	var out Budget
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		scopeID := ""
		if in.ScopeID != nil {
			scopeID = *in.ScopeID
		}
		if err := s.checkScope(ctx, tx, *in.Scope, scopeID); err != nil {
			return err
		}
		if err := s.checkChannels(ctx, tx, in.Channels); err != nil {
			return err
		}
		thresholds := in.Thresholds
		if thresholds == nil {
			thresholds = DefaultThresholds
		}
		channels, _ := json.Marshal(nonNil(in.Channels))
		budgetID := id.New()
		if _, err := tx.Exec(ctx, `INSERT INTO budgets (id, org_id, scope, scope_id, period, amount_usd, thresholds, channels)
			VALUES ($1, $2, $3, $4, $5, $6::numeric, $7, $8)`,
			budgetID, s.orgID, *in.Scope, emptyToNil(&scopeID), *in.Period, *in.AmountUSD, thresholds, channels); err != nil {
			return err
		}
		if err := audit(ctx, tx, by, "budget.create", map[string]any{"budget_id": budgetID}); err != nil {
			return err
		}
		var err error
		out, err = scanBudget(tx.QueryRow(ctx, `SELECT `+budgetColumns+` FROM budgets b WHERE b.id = $1`, budgetID))
		return err
	})
	return out, err
}

// UpdateBudget changes a budget.
func (s *Store) UpdateBudget(ctx context.Context, by, budgetID string, in BudgetInput) (Budget, error) {
	var out Budget
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		cur, err := scanBudget(tx.QueryRow(ctx, `SELECT `+budgetColumns+` FROM budgets b WHERE b.org_id = $1 AND b.id::text = $2 FOR UPDATE`, s.orgID, budgetID))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		next := cur
		if in.Scope != nil {
			next.Scope = *in.Scope
		}
		if in.ScopeID != nil {
			next.ScopeID = *in.ScopeID
		}
		if next.Scope == ScopeOrg {
			next.ScopeID = ""
		}
		if in.Period != nil {
			next.Period = *in.Period
		}
		if in.AmountUSD != nil {
			next.AmountUSD = *in.AmountUSD
		}
		if in.Thresholds != nil {
			next.Thresholds = in.Thresholds
		}
		if in.Channels != nil {
			next.Channels = in.Channels
		}
		if err := s.checkScope(ctx, tx, next.Scope, next.ScopeID); err != nil {
			return err
		}
		if in.Channels != nil {
			if err := s.checkChannels(ctx, tx, in.Channels); err != nil {
				return err
			}
		}
		channels, _ := json.Marshal(nonNil(next.Channels))
		if _, err := tx.Exec(ctx, `UPDATE budgets SET scope = $3, scope_id = $4, period = $5, amount_usd = $6::numeric, thresholds = $7, channels = $8
			WHERE org_id = $1 AND id::text = $2`,
			s.orgID, budgetID, next.Scope, emptyToNil(&next.ScopeID), next.Period, next.AmountUSD, next.Thresholds, channels); err != nil {
			return err
		}
		if err := audit(ctx, tx, by, "budget.update", map[string]any{"budget_id": budgetID}); err != nil {
			return err
		}
		out, err = scanBudget(tx.QueryRow(ctx, `SELECT `+budgetColumns+` FROM budgets b WHERE b.id::text = $1`, budgetID))
		return err
	})
	return out, err
}

// DeleteBudget removes a budget. Alerts it already sent stay in the history.
func (s *Store) DeleteBudget(ctx context.Context, by, budgetID string) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `DELETE FROM budgets WHERE org_id = $1 AND id::text = $2`, s.orgID, budgetID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return ErrNotFound
		}
		return audit(ctx, tx, by, "budget.delete", map[string]any{"budget_id": budgetID})
	})
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// Period is one budget period in the reporting time zone.
type Period struct {
	Key      string // "2026-12-05", "2026-W49" or "2026-12": the alert de-duplication key
	From, To string // inclusive dates, YYYY-MM-DD
}

// PeriodAt returns the day, ISO week (Monday to Sunday) or month that
// contains now, in loc.
func PeriodAt(period string, now time.Time, loc *time.Location) (Period, error) {
	t := now.In(loc)
	day := time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
	switch period {
	case PeriodDay:
		d := day.Format(time.DateOnly)
		return Period{Key: d, From: d, To: d}, nil
	case PeriodWeek:
		monday := day.AddDate(0, 0, -((int(day.Weekday()) + 6) % 7))
		y, w := monday.ISOWeek()
		return Period{Key: fmt.Sprintf("%04d-W%02d", y, w), From: monday.Format(time.DateOnly), To: monday.AddDate(0, 0, 6).Format(time.DateOnly)}, nil
	case PeriodMonth:
		first := time.Date(day.Year(), day.Month(), 1, 0, 0, 0, 0, time.UTC)
		return Period{Key: first.Format("2006-01"), From: first.Format(time.DateOnly), To: first.AddDate(0, 1, -1).Format(time.DateOnly)}, nil
	}
	return Period{}, fmt.Errorf("unknown period %q", period)
}

// BudgetStatus is a budget's spend in its current period.
type BudgetStatus struct {
	Period   Period
	SpentUSD string  // real cost so far, 6 decimals
	Percent  float64 // of the amount, e.g. 82.5
}

// BudgetFilter is the report filter that a budget's scope selects.
func BudgetFilter(b Budget, p Period) Filter {
	f := Filter{From: p.From, To: p.To}
	switch b.Scope {
	case ScopeTeam:
		f.Teams = []string{b.ScopeID}
	case ScopePerson:
		f.People = []string{b.ScopeID}
	case ScopeRepo:
		f.Repos = []string{b.ScopeID}
	}
	return f
}

// BudgetStatusAt returns a budget's real cost (D55) in the period containing now.
func (s *Store) BudgetStatusAt(ctx context.Context, b Budget, now time.Time) (BudgetStatus, error) {
	info, err := s.OrgInfo(ctx)
	if err != nil {
		return BudgetStatus{}, err
	}
	loc, err := time.LoadLocation(info.ReportingTZ)
	if err != nil {
		loc = time.UTC
	}
	p, err := PeriodAt(b.Period, now, loc)
	if err != nil {
		return BudgetStatus{}, err
	}
	var spent string
	var pct float64
	err = s.db.QueryRow(ctx, `
		SELECT round(coalesce(sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent), 0), 6)::text,
		       (round(coalesce(sum(e.cost_usd) FILTER (WHERE NOT e.is_api_equivalent), 0) * 100 / $10::numeric, 2))::float8`+effectiveFrom,
		append(s.filterArgs(BudgetFilter(b, p)), b.AmountUSD)...).Scan(&spent, &pct)
	if err != nil {
		return BudgetStatus{}, fmt.Errorf("budget spend: %w", err)
	}
	return BudgetStatus{Period: p, SpentUSD: spent, Percent: pct}, nil
}

// Crossed returns the thresholds at or below pct, in order.
func Crossed(thresholds []int, pct float64) []int {
	var out []int
	for _, t := range thresholds {
		if pct >= float64(t) {
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return out
}
