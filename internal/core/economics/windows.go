package economics

import (
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/data"
	"tokenomics/internal/core/registry"
)

// Rolling window spans, measured back from "now".
const (
	DaySpan   = 24 * time.Hour
	WeekSpan  = 7 * 24 * time.Hour
	MonthSpan = 30 * 24 * time.Hour
)

// WindowBucket is one time window's usage: the full categorized aggregate
// (grand total plus per-harness and per-model breakdowns) and its USD cost.
type WindowBucket struct {
	Aggregate data.Aggregate `json:"aggregate"`
	CostUSD   float64        `json:"cost_usd"`
}

// Windows holds the 1D/1W/1M/Total rollups. Because each shorter window is a
// subset of the next (Day ⊆ Week ⊆ Month ⊆ Total), token totals and cost are
// monotonic: Total ≥ 1M ≥ 1W ≥ 1D (VAL-WINDOW-001).
type Windows struct {
	Day   WindowBucket `json:"day"`
	Week  WindowBucket `json:"week"`
	Month WindowBucket `json:"month"`
	Total WindowBucket `json:"total"`
}

// BucketWindows buckets records into the four rolling windows relative to now,
// each broken down per harness and per model and priced with the cost engine.
// A record with a zero timestamp lands only in Total (it cannot be placed on the
// rolling timeline), matching data.FilterWindow semantics.
func BucketWindows(cfg config.Config, records []registry.UsageRecord, now time.Time) Windows {
	bucket := func(since time.Time) WindowBucket {
		q := registry.Query{}
		if !since.IsZero() {
			q.Since = since
		}
		in := data.FilterWindow(records, q)
		return WindowBucket{
			Aggregate: data.Summarize(in),
			CostUSD:   CostOfRecords(cfg, in, config.CostOptions{}).TotalUSD,
		}
	}
	return Windows{
		Day:   bucket(now.Add(-DaySpan)),
		Week:  bucket(now.Add(-WeekSpan)),
		Month: bucket(now.Add(-MonthSpan)),
		Total: bucket(time.Time{}),
	}
}
