// Package pricing estimates the cost of usage events from a table of model
// prices (pricing.yaml). Prices are held as micro-dollars per million tokens
// and costs are computed in integers, never floats.
package pricing

import (
	"bytes"
	_ "embed"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/tokenkitty/tokenkitty/pkg/event"
)

//go:embed pricing.yaml
var embedded []byte

// Prices are USD prices per million tokens.
type Prices struct {
	Input        event.Money
	Output       event.Money
	CacheWrite5m event.Money
	CacheWrite1h event.Money
	CacheRead    event.Money
}

// entry is one price period for one model.
type entry struct {
	effectiveFrom time.Time // zero means from the beginning
	base          Prices
	longThreshold int64 // 0 means no long-context tier
	long          Prices
}

// Table holds prices for many models.
type Table struct {
	// Snapshot is the date the prices were last checked, e.g. "2026-11-30".
	Snapshot string
	models   map[string][]entry // sorted by effectiveFrom
	// Plans are monthly subscription and seat prices (D44), sorted by name and date.
	Plans []Plan
}

// Plan is the monthly price of one subscription or seat plan, from a date.
type Plan struct {
	Name          string    // as in UsageEvent.Plan, e.g. "claude_pro"
	EffectiveFrom time.Time // zero means from the beginning
	MonthlyUSD    event.Money
	Source        string // the official page the price was copied from
}

// Default returns the price table built into the binary.
func Default() *Table {
	t, err := Parse(embedded)
	if err != nil {
		panic(fmt.Sprintf("embedded pricing.yaml is invalid: %v", err))
	}
	return t
}

// file mirrors pricing.yaml. Prices are strings so YAML never makes them floats.
type file struct {
	Snapshot string            `yaml:"snapshot"`
	Sources  map[string]string `yaml:"sources"`
	Models   []struct {
		Model    string `yaml:"model"`
		Provider string `yaml:"provider"`
		Prices   []struct {
			EffectiveFrom string `yaml:"effective_from"`
			priceFields   `yaml:",inline"`
			LongContext   *struct {
				ThresholdTokens int64 `yaml:"threshold_tokens"`
				priceFields     `yaml:",inline"`
			} `yaml:"long_context"`
		} `yaml:"prices"`
	} `yaml:"models"`
	Plans []struct {
		Plan          string `yaml:"plan"`
		MonthlyUSD    string `yaml:"monthly_usd"`
		EffectiveFrom string `yaml:"effective_from"`
		Source        string `yaml:"source"`
	} `yaml:"plans"`
}

type priceFields struct {
	Input        string `yaml:"input"`
	Output       string `yaml:"output"`
	CacheWrite5m string `yaml:"cache_write_5m"`
	CacheWrite1h string `yaml:"cache_write_1h"`
	CacheRead    string `yaml:"cache_read"`
}

func (f priceFields) parse() (Prices, error) {
	var p Prices
	for _, x := range []struct {
		name string
		in   string
		out  *event.Money
	}{
		{"input", f.Input, &p.Input},
		{"output", f.Output, &p.Output},
		{"cache_write_5m", f.CacheWrite5m, &p.CacheWrite5m},
		{"cache_write_1h", f.CacheWrite1h, &p.CacheWrite1h},
		{"cache_read", f.CacheRead, &p.CacheRead},
	} {
		v, err := event.ParseMoney(x.in)
		if err != nil {
			return Prices{}, fmt.Errorf("%s: %w", x.name, err)
		}
		*x.out = v
	}
	return p, nil
}

// Parse reads a pricing.yaml document. Unknown keys are rejected.
func Parse(data []byte) (*Table, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f file
	if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("parse pricing: %w", err)
	}
	if _, err := time.Parse(time.DateOnly, f.Snapshot); err != nil {
		return nil, fmt.Errorf("parse pricing: snapshot must be a YYYY-MM-DD date")
	}

	t := &Table{Snapshot: f.Snapshot, models: map[string][]entry{}}
	for _, m := range f.Models {
		id := NormalizeModel(m.Model)
		if id == "" || id != m.Model {
			return nil, fmt.Errorf("parse pricing: model %q must be a lowercase base ID", m.Model)
		}
		if _, dup := t.models[id]; dup {
			return nil, fmt.Errorf("parse pricing: model %s listed twice", id)
		}
		if len(m.Prices) == 0 {
			return nil, fmt.Errorf("parse pricing: model %s has no prices", id)
		}
		var entries []entry
		for i, p := range m.Prices {
			var e entry
			var err error
			if p.EffectiveFrom != "" {
				if e.effectiveFrom, err = time.Parse(time.DateOnly, p.EffectiveFrom); err != nil {
					return nil, fmt.Errorf("parse pricing: %s: effective_from must be YYYY-MM-DD", id)
				}
			} else if i > 0 {
				return nil, fmt.Errorf("parse pricing: %s: only the first price may omit effective_from", id)
			}
			if e.base, err = p.parse(); err != nil {
				return nil, fmt.Errorf("parse pricing: %s: %w", id, err)
			}
			if lc := p.LongContext; lc != nil {
				if lc.ThresholdTokens <= 0 {
					return nil, fmt.Errorf("parse pricing: %s: long_context needs threshold_tokens", id)
				}
				e.longThreshold = lc.ThresholdTokens
				if e.long, err = lc.parse(); err != nil {
					return nil, fmt.Errorf("parse pricing: %s long_context: %w", id, err)
				}
			}
			entries = append(entries, e)
		}
		slices.SortFunc(entries, func(a, b entry) int { return a.effectiveFrom.Compare(b.effectiveFrom) })
		for i := 1; i < len(entries); i++ {
			if entries[i].effectiveFrom.Equal(entries[i-1].effectiveFrom) {
				return nil, fmt.Errorf("parse pricing: %s: two prices start on the same date", id)
			}
		}
		t.models[id] = entries
	}
	if len(t.models) == 0 {
		return nil, errors.New("parse pricing: no models")
	}

	seen := map[string]bool{}
	for _, p := range f.Plans {
		if err := event.CheckPlan(p.Plan); err != nil || p.Plan == "" {
			return nil, fmt.Errorf("parse pricing: plan %q: invalid name", p.Plan)
		}
		var pl Plan
		pl.Name, pl.Source = p.Plan, p.Source
		if p.EffectiveFrom != "" {
			d, err := time.Parse(time.DateOnly, p.EffectiveFrom)
			if err != nil {
				return nil, fmt.Errorf("parse pricing: plan %s: effective_from must be YYYY-MM-DD", p.Plan)
			}
			pl.EffectiveFrom = d
		}
		key := p.Plan + "@" + pl.EffectiveFrom.Format(time.DateOnly)
		if seen[key] {
			return nil, fmt.Errorf("parse pricing: plan %s listed twice from the same date", p.Plan)
		}
		seen[key] = true
		m, err := event.ParseMoney(p.MonthlyUSD)
		if err != nil || m < 0 {
			return nil, fmt.Errorf("parse pricing: plan %s: monthly_usd must be a quoted amount such as \"20\"", p.Plan)
		}
		if !strings.HasPrefix(p.Source, "https://") {
			return nil, fmt.Errorf("parse pricing: plan %s: source must be the https URL of the official price page", p.Plan)
		}
		pl.MonthlyUSD = m
		t.Plans = append(t.Plans, pl)
	}
	slices.SortFunc(t.Plans, func(a, b Plan) int {
		if c := strings.Compare(a.Name, b.Name); c != 0 {
			return c
		}
		return a.EffectiveFrom.Compare(b.EffectiveFrom)
	})
	return t, nil
}

var (
	cloudPrefix = regexp.MustCompile(`^(?:[a-z]{2,4}\.)?anthropic\.`)
	dateSuffix  = regexp.MustCompile(`(?:-\d{8}|@\d{8})(?:-v\d+(?::\d+)?)?$|-v\d+(?::\d+)?$`)
)

// NormalizeModel maps a reported model name to the base ID used in the price
// table: lowercased, without cloud prefixes such as "us.anthropic.", and
// without date or version suffixes such as "-20251001" or "-v1:0".
func NormalizeModel(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	m = cloudPrefix.ReplaceAllString(m, "")
	return dateSuffix.ReplaceAllString(m, "")
}

// lookup returns the prices for model in effect at time at.
func (t *Table) lookup(model string, at time.Time) (entry, bool) {
	entries, ok := t.models[NormalizeModel(model)]
	if !ok {
		return entry{}, false
	}
	// the last entry that started on or before at; the first always applies
	chosen := entries[0]
	for _, e := range entries[1:] {
		if e.effectiveFrom.After(at) {
			break
		}
		chosen = e
	}
	return chosen, true
}

// Estimate returns the estimated cost of tok tokens on model at time at.
// ok is false when the model has no price.
func (t *Table) Estimate(model string, at time.Time, tok event.Tokens) (cost event.Money, ok bool) {
	e, ok := t.lookup(model, at)
	if !ok {
		return 0, false
	}
	p := e.base
	if e.longThreshold > 0 && tok.Input+tok.CacheRead+tok.CacheWrite > e.longThreshold {
		p = e.long
	}
	write1h := min(max(tok.CacheWrite1h, 0), tok.CacheWrite)

	// token × (micro-dollars per million tokens) = pico-dollars ×1e-6; sum exactly, round once
	total := tok.Input*int64(p.Input) +
		tok.Output*int64(p.Output) +
		tok.CacheRead*int64(p.CacheRead) +
		(tok.CacheWrite-write1h)*int64(p.CacheWrite5m) +
		write1h*int64(p.CacheWrite1h)
	return event.Money((total + 500_000) / 1_000_000), true
}

// Has reports whether the table has a price for model.
func (t *Table) Has(model string) bool {
	_, ok := t.models[NormalizeModel(model)]
	return ok
}
