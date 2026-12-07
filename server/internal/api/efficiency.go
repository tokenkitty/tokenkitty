package api

import (
	"fmt"
	"net/http"
)

// MinMergedPRs is how many merged PRs a repo needs before its cost per merged
// PR is shown: below it, one PR more or less swings the figure too much.
const MinMergedPRs = 3

type efficiencyJSON struct {
	Repo                 string  `json:"repo"`
	MergedPRs            int64   `json:"merged_prs"`
	CostRealUSD          string  `json:"cost_real_usd"`
	CostAPIEquivalentUSD string  `json:"cost_api_equivalent_usd"`
	RealPerPR            *string `json:"cost_real_per_pr_usd"`
	APIEquivalentPerPR   *string `json:"cost_api_equivalent_per_pr_usd"`
}

// perPR divides a 6-decimal amount by n PRs, rounding half up to 6 decimals.
func perPR(amount string, n int64) string {
	micros := money(amount)
	q := (micros*2 + n) / (2 * n)
	return fmt.Sprintf("%d.%06d", q/1_000_000, q%1_000_000)
}

// efficiencyHandler serves GET /api/v1/efficiency: spend and merged PRs per
// repo, and cost per merged PR where at least MinMergedPRs merged (D60). It
// takes the report filters; spend is attributed by repo.
func efficiencyHandler(o Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rep, ok := parseReport(o, w, r)
		if !ok {
			return
		}
		rows, err := o.Reports.Efficiency(r.Context(), rep.filter)
		if err != nil {
			reportFailed(o, w, err)
			return
		}
		out := make([]efficiencyJSON, 0, len(rows))
		var total int64
		for _, e := range rows {
			j := efficiencyJSON{Repo: e.Repo, MergedPRs: e.MergedPRs, CostRealUSD: e.CostRealUSD, CostAPIEquivalentUSD: e.CostAPIEquivalentUSD}
			if e.MergedPRs >= MinMergedPRs {
				realPer, equivPer := perPR(e.CostRealUSD, e.MergedPRs), perPR(e.CostAPIEquivalentUSD, e.MergedPRs)
				j.RealPerPR, j.APIEquivalentPerPR = &realPer, &equivPer
			}
			total += e.MergedPRs
			out = append(out, j)
		}
		body := rep.rangeJSON()
		body["min_merged_prs"] = MinMergedPRs
		body["merged_prs"] = total
		body["repos"] = out
		writeJSON(w, http.StatusOK, body)
	}
}
