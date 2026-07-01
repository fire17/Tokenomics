package engine

import (
	"context"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/data"
	"tokenomics/internal/core/economics"
	"tokenomics/internal/core/providers"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/snapshot"
)

// ingest resolves the configured DataProvider and returns every usage record
// for the machine, degrading to nil on any error so the snapshot still
// assembles. Provider selection is configurable via opts.DataProviderID (with
// native fallback) or fully injectable via opts.Provider.
func ingest(ctx context.Context, opts Options) []registry.UsageRecord {
	provider := opts.Provider
	if provider == nil {
		provider, _ = providers.SelectData(ctx, providers.DefaultData(), opts.DataProviderID)
	}
	res, err := provider.Usage(ctx, registry.Query{})
	if err != nil {
		return nil
	}
	return res.Records
}

// windows rolls ingested usage into the day/week/month/total views relative to
// now (rolling 24h / 7d / 30d), pricing each window with the economics cost
// engine. Token totals and per-window cost are both live.
func windows(cfg config.Config, records []registry.UsageRecord, now time.Time) snapshot.UsageWindows {
	w := economics.BucketWindows(cfg, records, now)
	project := func(b economics.WindowBucket) snapshot.WindowSummary {
		return snapshot.WindowSummary{Tokens: tokenTotals(b.Aggregate.Total), CostUSD: b.CostUSD}
	}
	return snapshot.UsageWindows{
		Day:   project(w.Day),
		Week:  project(w.Week),
		Month: project(w.Month),
		Total: project(w.Total),
	}
}

// dailySeriesDays is the length of the trailing daily usage series (≈2 weeks) the
// snapshot carries for sparkline trends.
const dailySeriesDays = 14

// dailySeries builds the trailing per-calendar-day usage series (oldest→newest),
// bucketing records by their UTC date and pricing each day with the cost engine.
// The window is a fixed length ending at now (UTC), so every day is present even
// with no usage (zero values) — giving the frontend a stable, gap-free timeline
// to draw a sparkline over. Records with a zero timestamp cannot be placed on the
// timeline and are omitted (matching the rolling-window semantics).
func dailySeries(cfg config.Config, records []registry.UsageRecord, now time.Time, days int) []snapshot.DailyPoint {
	if days <= 0 {
		days = dailySeriesDays
	}
	byDay := map[string][]registry.UsageRecord{}
	for _, r := range records {
		if r.Timestamp.IsZero() {
			continue
		}
		key := r.Timestamp.UTC().Format("2006-01-02")
		byDay[key] = append(byDay[key], r)
	}
	end := now.UTC()
	out := make([]snapshot.DailyPoint, 0, days)
	for i := days - 1; i >= 0; i-- {
		key := end.AddDate(0, 0, -i).Format("2006-01-02")
		recs := byDay[key]
		out = append(out, snapshot.DailyPoint{
			Date:    key,
			Tokens:  data.Summarize(recs).Total.TotalTokens,
			CostUSD: economics.CostOfRecords(cfg, recs, config.CostOptions{}).TotalUSD,
		})
	}
	return out
}

// harnessTotals is the grand token tally for one harness's records.
func harnessTotals(records []registry.UsageRecord) snapshot.TokenTotals {
	return tokenTotals(data.Summarize(records).Total)
}

// usageModels builds the per-model breakdown for one harness's records,
// deterministically ordered by model name, carrying a representative effort and
// the per-model USD cost from the economics cost engine.
func usageModels(cfg config.Config, records []registry.UsageRecord) []snapshot.ModelUsage {
	if len(records) == 0 {
		return nil
	}
	agg := data.Summarize(records)
	cost := economics.CostOfRecords(cfg, records, config.CostOptions{})
	effort := map[string]string{}
	for _, r := range records {
		m := r.Model
		if m == "" {
			m = "unknown"
		}
		if effort[m] == "" && r.Effort != "" {
			effort[m] = r.Effort
		}
	}
	out := make([]snapshot.ModelUsage, 0, len(agg.ByModel))
	for _, m := range agg.Models() {
		out = append(out, snapshot.ModelUsage{
			Model:   m,
			Effort:  effort[m],
			Tokens:  tokenTotals(agg.ByModel[m]),
			CostUSD: cost.ByModel[m],
		})
	}
	return out
}

// tokenTotals projects a data.Bucket into the snapshot's TokenTotals view.
func tokenTotals(b data.Bucket) snapshot.TokenTotals {
	return snapshot.TokenTotals{
		InputTokens:         b.InputTokens,
		OutputTokens:        b.OutputTokens,
		CacheReadTokens:     b.CacheReadTokens,
		CacheCreationTokens: b.CacheCreationTokens,
		TotalTokens:         b.TotalTokens,
	}
}
