package store

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/tokenkitty/tokenkitty/pricing"
)

// beginning stands for "from the beginning" in plan_prices.effective_from.
var beginning = time.Date(1, 1, 1, 0, 0, 0, 0, time.UTC)

// syncPlanPrices replaces the plan prices in the database with plans from
// pricing.yaml, so reports price plan fees with the prices this server ships
// with (D44). It runs at startup, in one transaction.
func syncPlanPrices(ctx context.Context, db pgx.Tx, plans []pricing.Plan) error {
	if _, err := db.Exec(ctx, `DELETE FROM plan_prices`); err != nil {
		return fmt.Errorf("sync plan prices: %w", err)
	}
	for _, p := range plans {
		from := p.EffectiveFrom
		if from.IsZero() {
			from = beginning
		}
		if _, err := db.Exec(ctx, `INSERT INTO plan_prices (plan, effective_from, monthly_usd, source) VALUES ($1, $2, $3::numeric, $4)`,
			p.Name, from, p.MonthlyUSD.String(), p.Source); err != nil {
			return fmt.Errorf("sync plan prices: %s: %w", p.Name, err)
		}
	}
	return nil
}

// SyncPlanPrices stores the plan prices of the store's price table.
func (s *Store) SyncPlanPrices(ctx context.Context) error {
	var plans []pricing.Plan
	if s.prices != nil {
		plans = s.prices.Plans
	}
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error { return syncPlanPrices(ctx, tx, plans) })
}
