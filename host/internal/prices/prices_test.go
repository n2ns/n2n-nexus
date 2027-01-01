package prices

import (
	"math"
	"testing"
	"time"
)

func TestCost(t *testing.T) {
	table, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	sunday := time.Date(2027, 1, 3, 2, 0, 0, 0, time.UTC)
	const m = 1_000_000
	for _, c := range []struct {
		use  Use
		want float64
	}{
		{Use{Model: "claude-opus-5-6[1m]", Input: m, CacheRead: m, CacheWrite: m, CacheWriteLong: m, Output: m}, 4 + .2 + 5 + 8 + 20},
		{Use{Model: "claude-opus-5-6", Fast: true, Input: m, Output: m}, 48},
		{Use{Model: "claude-haiku-4-5-20251001", Output: m}, 5},
		{Use{Model: "claude-haiku-5-5", Input: 50_000, CacheRead: 50_001}, .05*.5 + .050001*.05},
		{Use{Model: "gpt-6.3-astra", Input: 1000, CacheRead: 271_000, Output: 1000}, .008 + .1084 + .04},
		{Use{Model: "gpt-6.3-astra", Input: 1001, CacheRead: 271_000, Output: 1000}, .016016 + .2168 + .06},
		{Use{Model: "gemini-4-neon-xhigh", Input: m}, 3},
		{Use{Model: "deepseek-flash", Input: m, At: sunday}, .15},
		{Use{Model: "deepseek-flash", Input: m, At: sunday.AddDate(0, 0, 1)}, .3},
		{Use{Model: "deepseek-flash", Input: m, At: sunday.AddDate(0, 0, -2)}, .15},
	} {
		if got, ok := table.Cost(c.use); !ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("%+v: %v %v, want %v", c.use, got, ok, c.want)
		}
	}
	if _, ok := table.Cost(Use{Model: "someone-else"}); ok {
		t.Error("a model without a price has one")
	}
}
