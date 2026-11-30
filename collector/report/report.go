// Package report builds the offline usage report printed by `tokenkitty local`.
package report

import (
	"cmp"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/tokenkitty/tokenkitty/pkg/event"
	"github.com/tokenkitty/tokenkitty/pricing"
)

// Row is the usage for one day, model and repo.
type Row struct {
	Day      string // YYYY-MM-DD in the report's time zone
	Model    string
	Repo     string
	Calls    int
	Tokens   event.Tokens
	Cost     event.Money // estimated; excludes unpriced calls
	Unpriced int         // calls with no price for their model
}

// Report is a usage table with totals.
type Report struct {
	Rows           []Row
	Total          Row
	Snapshot       string   // price table date
	UnpricedModels []string // models with no price
}

// Build groups events by day (in loc), model and repo, and estimates each
// group's cost with table.
func Build(events []event.UsageEvent, table *pricing.Table, loc *time.Location) Report {
	type key struct{ day, model, repo string }
	rows := map[key]*Row{}
	unpriced := map[string]bool{}
	var total Row

	for _, e := range events {
		k := key{e.OccurredAt.In(loc).Format(time.DateOnly), e.Model, e.Repo}
		r := rows[k]
		if r == nil {
			r = &Row{Day: k.day, Model: k.model, Repo: k.repo}
			rows[k] = r
		}
		cost, ok := table.Estimate(e.Model, e.OccurredAt, e.Tokens)
		for _, x := range []*Row{r, &total} {
			x.Calls++
			addTokens(&x.Tokens, e.Tokens)
			x.Cost += cost
			if !ok {
				x.Unpriced++
			}
		}
		if !ok {
			unpriced[e.Model] = true
		}
	}

	out := Report{Total: total, Snapshot: table.Snapshot}
	for _, r := range rows {
		out.Rows = append(out.Rows, *r)
	}
	slices.SortFunc(out.Rows, func(a, b Row) int {
		return cmp.Or(
			cmp.Compare(a.Day, b.Day),
			cmp.Compare(b.Cost, a.Cost), // most expensive first within a day
			cmp.Compare(a.Model, b.Model),
			cmp.Compare(a.Repo, b.Repo),
		)
	})
	for m := range unpriced {
		out.UnpricedModels = append(out.UnpricedModels, m)
	}
	slices.Sort(out.UnpricedModels)
	return out
}

func addTokens(dst *event.Tokens, t event.Tokens) {
	dst.Input += t.Input
	dst.Output += t.Output
	dst.CacheRead += t.CacheRead
	dst.CacheWrite += t.CacheWrite
	dst.CacheWrite1h += t.CacheWrite1h
	dst.Reasoning += t.Reasoning
}

// Render writes the report as an aligned text table.
func (r Report) Render(w io.Writer) error {
	if len(r.Rows) == 0 {
		_, err := fmt.Fprintln(w, "No usage found in this period.")
		return err
	}
	table := [][]string{{"DAY", "MODEL", "REPO", "CALLS", "INPUT", "OUTPUT", "CACHE WRITE", "CACHE READ", "EST. COST"}}
	for _, row := range r.Rows {
		table = append(table, []string{row.Day, row.Model, orDash(row.Repo), count(int64(row.Calls)), count(row.Tokens.Input),
			count(row.Tokens.Output), count(row.Tokens.CacheWrite), count(row.Tokens.CacheRead), cost(row)})
	}
	t := r.Total
	table = append(table, []string{"TOTAL", "", "", count(int64(t.Calls)), count(t.Tokens.Input), count(t.Tokens.Output),
		count(t.Tokens.CacheWrite), count(t.Tokens.CacheRead), cost(t)})
	if err := writeTable(w, table, 3); err != nil {
		return err
	}

	fmt.Fprintf(w, "\nEstimated at API list prices (prices: snapshot %s). On a subscription plan this is\nthe API-equivalent value, not what you pay.\n", r.Snapshot)
	if len(r.UnpricedModels) > 0 {
		fmt.Fprintf(w, "No price for: %s. Their calls are not included in the cost.\n", strings.Join(r.UnpricedModels, ", "))
	}
	return nil
}

// writeTable prints rows in aligned columns: the first textCols columns
// left-aligned, the rest (numbers) right-aligned, two spaces apart.
func writeTable(w io.Writer, rows [][]string, textCols int) error {
	widths := make([]int, len(rows[0]))
	for _, row := range rows {
		for i, cell := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	for _, row := range rows {
		var b strings.Builder
		for i, cell := range row {
			pad := strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell))
			if i > 0 {
				b.WriteString("  ")
			}
			if i < textCols {
				b.WriteString(cell + pad)
			} else {
				b.WriteString(pad + cell)
			}
		}
		if _, err := fmt.Fprintln(w, strings.TrimRight(b.String(), " ")); err != nil {
			return err
		}
	}
	return nil
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

// count formats n with thousands separators.
func count(n int64) string {
	s := strconv.FormatInt(n, 10)
	start := len(s) % 3
	if start == 0 {
		start = 3
	}
	var b strings.Builder
	b.WriteString(s[:start])
	for i := start; i < len(s); i += 3 {
		b.WriteByte(',')
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

// cost formats a row's cost in dollars and cents, marking partly or fully unpriced rows.
func cost(r Row) string {
	if r.Unpriced == r.Calls {
		return "unpriced"
	}
	cents := (int64(r.Cost) + 5000) / 10_000 // micro-dollars to cents, rounded
	s := "$" + count(cents/100) + fmt.Sprintf(".%02d", cents%100)
	if r.Unpriced > 0 {
		s += "*"
	}
	return s
}
