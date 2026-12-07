package api

import (
	"encoding/json"
	"testing"

	"github.com/tokenkitty/tokenkitty/server/internal/store"
)

func TestPerPR(t *testing.T) {
	cases := []struct {
		amount string
		n      int64
		want   string
	}{
		{"30.000000", 3, "10.000000"},
		{"10.000000", 3, "3.333333"},
		{"20.000000", 3, "6.666667"}, // rounds half up
		{"0.000000", 5, "0.000000"},
		{"1234.567890", 4, "308.641973"},
	}
	for _, tc := range cases {
		if got := perPR(tc.amount, tc.n); got != tc.want {
			t.Errorf("perPR(%s, %d) = %s, want %s", tc.amount, tc.n, got, tc.want)
		}
	}
}

func TestEfficiencyEndpoint(t *testing.T) {
	r := &fakeReports{org: store.OrgInfo{Name: "Acme", ReportingTZ: "UTC"}, eff: []store.RepoEfficiency{
		{Repo: "github.com/acme/api", MergedPRs: 4, CostRealUSD: "30.000000", CostAPIEquivalentUSD: "90.000000"},
		{Repo: "github.com/acme/web", MergedPRs: 2, CostRealUSD: "10.000000", CostAPIEquivalentUSD: "0.000000"},
	}}
	h := reportHandler(r)
	rec := getAs(h, adminToken, "/api/v1/efficiency?from=2026-12-01&to=2026-12-03&repo=github.com/acme/api&repo=github.com/acme/web")
	if rec.Code != 200 {
		t.Fatalf("status %d %s", rec.Code, rec.Body)
	}
	var body struct {
		From         string `json:"from"`
		MinMergedPRs int    `json:"min_merged_prs"`
		MergedPRs    int64  `json:"merged_prs"`
		Repos        []struct {
			Repo      string  `json:"repo"`
			MergedPRs int64   `json:"merged_prs"`
			RealPer   *string `json:"cost_real_per_pr_usd"`
			EquivPer  *string `json:"cost_api_equivalent_per_pr_usd"`
		} `json:"repos"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.From != "2026-12-01" || body.MinMergedPRs != 3 || body.MergedPRs != 6 || len(body.Repos) != 2 {
		t.Fatalf("body %+v", body)
	}
	api, web := body.Repos[0], body.Repos[1]
	if api.RealPer == nil || *api.RealPer != "7.500000" || *api.EquivPer != "22.500000" {
		t.Errorf("api %+v", api)
	}
	// fewer than 3 merged PRs: no per-PR figure
	if web.RealPer != nil || web.EquivPer != nil {
		t.Errorf("web %+v", web)
	}
	if f := r.filters[len(r.filters)-1]; len(f.Repos) != 2 || f.To != "2026-12-03" {
		t.Errorf("filter %+v", f)
	}

	// a developer only ever sees their own PRs and spend
	getAs(h, selfToken, "/api/v1/efficiency")
	if f := r.filters[len(r.filters)-1]; len(f.People) != 1 || f.People[0] == "" {
		t.Errorf("self filter %+v", f)
	}
	if rec := get(h, "/api/v1/efficiency", nil); rec.Code != 401 {
		t.Errorf("anonymous: %d", rec.Code)
	}
}
