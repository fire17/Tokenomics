package economics

import (
	"testing"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/registry"
)

// TestBucketWindows_ClockSkew is the clock-skew regression fixture (VAL-WINDOW-002).
// Real harness logs occasionally carry records whose timestamps are in the FUTURE
// (a machine with a fast clock, or a mis-parsed TZ) or OUT OF ORDER relative to
// their neighbours. The rolling-window bucketer must degrade gracefully on both.
//
// Documented degrade behaviour, asserted below (the code's ACTUAL behaviour, not a
// redesign):
//
//   - BucketWindows sets only a Since bound (now - span) and never an Until bound,
//     so a future-timestamped record is NOT before any window's Since and lands in
//     EVERY rolling window (Day/Week/Month/Total). It is treated as "recent" usage.
//     This is a deliberate, benign choice: future skew slightly inflates the recent
//     windows rather than being silently dropped, and monotonicity still holds.
//   - The window filter (data.FilterWindow) is a pure per-record predicate with NO
//     cross-record ordering assumption, so out-of-order input yields identical
//     buckets to sorted input.
//   - The window/pricing path performs NO timestamp subtraction (Before/After only,
//     plus date-keyed price lookup), so a future or skewed timestamp can never
//     produce a negative duration or a negative token/cost total, and never panics.
func TestBucketWindows_ClockSkew(t *testing.T) {
	cfg := config.MustDefault()
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)

	at := func(ts time.Time, total int64) registry.UsageRecord {
		return registry.UsageRecord{
			Harness: "claude", Model: "claude-opus-4-8", Timestamp: ts,
			InputTokens: total, TotalTokens: total,
		}
	}
	// Deliberately built OUT OF CHRONOLOGICAL ORDER, and including a future record.
	records := []registry.UsageRecord{
		at(now.Add(10*24*time.Hour*-1), 400), // month/total (10d ago)
		at(now.Add(48*time.Hour), 500),       // FUTURE (+2d) — must not panic/negative
		at(now.Add(-1*time.Hour), 100),       // day/week/month/total (1h ago)
		at(now.Add(-40*24*time.Hour), 800),   // total only (40d ago)
		at(time.Time{}, 70),                  // zero timestamp → total only
		at(now.Add(-3*24*time.Hour), 200),    // week/month/total (3d ago)
	}

	w := BucketWindows(cfg, records, now)

	day := w.Day.Aggregate.Total.TotalTokens
	week := w.Week.Aggregate.Total.TotalTokens
	month := w.Month.Aggregate.Total.TotalTokens
	total := w.Total.Aggregate.Total.TotalTokens

	// Future(500) + recent(100) both fall in the Day window — the future record is
	// counted as "recent" because there is no upper bound. This pins the degrade.
	if day != 600 {
		t.Errorf("day window = %d, want 600 (future 500 counted as recent + recent 100)", day)
	}
	if week != 800 || month != 1200 || total != 2070 {
		t.Errorf("window totals = day %d / week %d / month %d / total %d, want 600/800/1200/2070",
			day, week, month, total)
	}

	// Monotonicity survives future + out-of-order skew (VAL-WINDOW-001 must still hold).
	if !(total >= month && month >= week && week >= day) {
		t.Errorf("monotonicity Total≥1M≥1W≥1D violated under skew: %d/%d/%d/%d", day, week, month, total)
	}

	// No negatives anywhere — tokens and cost are non-negative on every window.
	for name, b := range map[string]WindowBucket{"day": w.Day, "week": w.Week, "month": w.Month, "total": w.Total} {
		if b.Aggregate.Total.TotalTokens < 0 {
			t.Errorf("%s window has negative tokens: %d", name, b.Aggregate.Total.TotalTokens)
		}
		if b.CostUSD < 0 {
			t.Errorf("%s window has negative cost: %v", name, b.CostUSD)
		}
	}

	// Order-invariance: bucketing the SAME records in reverse order is identical.
	reversed := make([]registry.UsageRecord, len(records))
	for i := range records {
		reversed[i] = records[len(records)-1-i]
	}
	rw := BucketWindows(cfg, reversed, now)
	if rw.Day.Aggregate.Total.TotalTokens != day || rw.Week.Aggregate.Total.TotalTokens != week ||
		rw.Month.Aggregate.Total.TotalTokens != month || rw.Total.Aggregate.Total.TotalTokens != total {
		t.Error("window totals are not invariant under input reordering (out-of-order skew must not matter)")
	}
}
