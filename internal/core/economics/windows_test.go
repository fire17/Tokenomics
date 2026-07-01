package economics

import (
	"testing"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/registry"
)

// VAL-WINDOW-001: records spanning the rolling windows bucket into 1D/1W/1M/Total
// with the expected per-window sums, a per-harness/per-model breakdown, and the
// Total ≥ 1M ≥ 1W ≥ 1D monotonicity.
func TestBucketWindows(t *testing.T) {
	cfg := config.MustDefault()
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	rec := func(h, m string, ago time.Duration, total int64) registry.UsageRecord {
		return registry.UsageRecord{
			Harness: h, Model: m, Timestamp: now.Add(-ago),
			InputTokens: total, TotalTokens: total,
		}
	}
	records := []registry.UsageRecord{
		rec("claude", "claude-opus-4-8", 1*time.Hour, 100),      // in Day/Week/Month/Total
		rec("codex", "gpt-5.5", 2*time.Hour, 50),                // in Day/Week/Month/Total
		rec("claude", "claude-opus-4-8", 3*24*time.Hour, 200),   // Week/Month/Total
		rec("claude", "claude-opus-4-8", 10*24*time.Hour, 400),  // Month/Total
		rec("claude", "claude-haiku-4-5", 40*24*time.Hour, 800), // Total only
	}

	w := BucketWindows(cfg, records, now)

	got := map[string]int64{
		"day":   w.Day.Aggregate.Total.TotalTokens,
		"week":  w.Week.Aggregate.Total.TotalTokens,
		"month": w.Month.Aggregate.Total.TotalTokens,
		"total": w.Total.Aggregate.Total.TotalTokens,
	}
	want := map[string]int64{"day": 150, "week": 350, "month": 750, "total": 1550}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s window total = %d, want %d", k, got[k], v)
		}
	}

	// Monotonicity on tokens AND cost (each window is a subset of the next).
	if !(w.Total.Aggregate.Total.TotalTokens >= w.Month.Aggregate.Total.TotalTokens &&
		w.Month.Aggregate.Total.TotalTokens >= w.Week.Aggregate.Total.TotalTokens &&
		w.Week.Aggregate.Total.TotalTokens >= w.Day.Aggregate.Total.TotalTokens) {
		t.Error("token monotonicity Total≥1M≥1W≥1D violated")
	}
	if !(w.Total.CostUSD >= w.Month.CostUSD && w.Month.CostUSD >= w.Week.CostUSD && w.Week.CostUSD >= w.Day.CostUSD) {
		t.Errorf("cost monotonicity violated: %v/%v/%v/%v", w.Day.CostUSD, w.Week.CostUSD, w.Month.CostUSD, w.Total.CostUSD)
	}

	// Per-harness + per-model breakdowns are populated (VAL-WINDOW-001 requires
	// the split, not just a grand total).
	if w.Total.Aggregate.ByHarness["claude"].TotalTokens != 1500 || w.Total.Aggregate.ByHarness["codex"].TotalTokens != 50 {
		t.Errorf("per-harness total = %+v, want claude 1500 / codex 50", w.Total.Aggregate.ByHarness)
	}
	if w.Total.Aggregate.ByModel["claude-opus-4-8"].TotalTokens != 700 || w.Total.Aggregate.ByModel["claude-haiku-4-5"].TotalTokens != 800 {
		t.Errorf("per-model total = %+v, want opus 700 / haiku 800", w.Total.Aggregate.ByModel)
	}
}
