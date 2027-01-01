// Package prices values the tokens of a response at the API prices in prices.json.
package prices

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"time"
)

//go:embed prices.json
var raw []byte

type rates struct{ Input, CacheRead, CacheWrite, CacheWriteLong, Output float64 }

type price struct {
	rates
	Above *struct {
		Tokens int64
		rates
	}
	Fast float64
	Peak *struct {
		Factor float64
		Hours  [][2]int
	}
}

// Table is prices.json.
type Table struct {
	Checked string
	// ChinaHolidays are days without peak hours.
	ChinaHolidays []string
	Models        map[string]price
}

// Use is what one response used. Input is without what came from or went into the cache.
type Use struct {
	Model                                                string
	Fast                                                 bool
	At                                                   time.Time
	Input, CacheRead, CacheWrite, CacheWriteLong, Output int64
}

// Load reads the embedded table.
func Load() (*Table, error) {
	var t Table
	return &t, json.Unmarshal(raw, &t)
}

// Clients add a date (claude-haiku-4-5-20251001), a context size ([1m]) or the effort (gemini-4-neon-high).
var suffix = regexp.MustCompile(`(\[1m\]|-\d{8}|-\d{4}-\d{2}-\d{2}|-(minimal|low|medium|high|xhigh|max))$`)

var china = time.FixedZone("", 8*60*60)

func (t *Table) find(model string) (price, bool) {
	model = strings.ToLower(model)
	for {
		if p, ok := t.Models[model]; ok {
			return p, true
		}
		cut := suffix.ReplaceAllString(model, "")
		if cut == model {
			return price{}, false
		}
		model = cut
	}
}

// Cost is the price of u in USD; false when the model has none.
func (t *Table) Cost(u Use) (float64, bool) {
	p, ok := t.find(u.Model)
	if !ok {
		return 0, false
	}
	r, factor := p.rates, 1.0
	if p.Above != nil && u.Input+u.CacheRead+u.CacheWrite+u.CacheWriteLong > p.Above.Tokens {
		r = p.Above.rates
	}
	if u.Fast && p.Fast > 0 {
		factor = p.Fast
	}
	if at := u.At.UTC(); p.Peak != nil && at.Weekday() != time.Saturday && at.Weekday() != time.Sunday && !slices.Contains(t.ChinaHolidays, at.In(china).Format(time.DateOnly)) {
		for _, h := range p.Peak.Hours {
			if at.Hour() >= h[0] && at.Hour() < h[1] {
				factor *= p.Peak.Factor
			}
		}
	}
	return factor * (float64(u.Input)*r.Input + float64(u.CacheRead)*r.CacheRead + float64(u.CacheWrite)*r.CacheWrite +
		float64(u.CacheWriteLong)*r.CacheWriteLong + float64(u.Output)*r.Output) / 1e6, true
}
