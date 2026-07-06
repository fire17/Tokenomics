package engine

import (
	"fmt"
	"strings"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/data"
	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/economics"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/snapshot"
)

// priceStalenessThreshold is how long after the pricing catalog's provenance
// access_date the prices are still considered fresh. Past it, savings() adds an
// honest "prices may be stale" caveat (the catalog is hand-maintained, so its
// numbers age). Measured against the engine's injected clock, never time.Now.
const priceStalenessThreshold = 30 * 24 * time.Hour

// claudePlanMonthlyUSD maps a detected Claude plan tier (e.g. "Max 20x") to its
// configured monthly price. Costs come from the editable config table, never a
// magic number in logic (AGENTS.md rule #5). ok is false for unknown/free tiers.
func claudePlanMonthlyUSD(cfg config.Config, tier string) (float64, bool) {
	t := strings.ToLower(tier)
	var key string
	switch {
	case strings.Contains(t, "20x"):
		key = "claude_max20x"
	case strings.Contains(t, "5x"):
		key = "claude_max5x"
	case strings.Contains(t, "pro"):
		key = "claude_pro"
	default:
		return 0, false
	}
	v, ok := cfg.Plans[key]
	return v, ok && v > 0
}

// cheapestClaudeModel returns the Claude-provider model with the lowest input
// price at t (the natural model-swap target), or "" when none is priced.
func cheapestClaudeModel(cfg config.Config, t time.Time) string {
	best := ""
	bestPrice := 0.0
	for _, m := range cfg.Models {
		if m.Provider != "claude" {
			continue
		}
		p, ok := m.PriceAt(t)
		if !ok {
			continue
		}
		if best == "" || p.InputPerMTok < bestPrice {
			best, bestPrice = m.Name, p.InputPerMTok
		}
	}
	return best
}

// topCostClaudeModel returns the Claude model carrying the most USD cost in the
// record set (the biggest model-swap opportunity), or "" when none.
func topCostClaudeModel(cfg config.Config, records []registry.UsageRecord) string {
	cost := economics.CostOfRecords(cfg, records, config.CostOptions{})
	best := ""
	bestCost := 0.0
	for _, m := range cfg.Models {
		if m.Provider != "claude" {
			continue
		}
		if c := cost.ByModel[m.Name]; c > bestCost {
			best, bestCost = m.Name, c
		}
	}
	return best
}

// savings computes the live economic savings figures for the snapshot. The
// plan-subsidy multiplier is computed from real usage (api_list_value ÷ prorated
// plan cost), never hardcoded (VAL-CLAIMS-001). Configurable estimates are named
// in Estimates and explained in Caveats.
func savings(cfg config.Config, records []registry.UsageRecord, det detect.Result, now time.Time) snapshot.Savings {
	cacheUSD := economics.CacheSavingsUSD(cfg, records)
	compactionUSD := economics.CompactionSavingsUSD(cfg, records)

	// Model-swap opportunity: the priciest Claude model → the cheapest one.
	var swapUSD float64
	from := topCostClaudeModel(cfg, records)
	to := cheapestClaudeModel(cfg, now)
	if from != "" && to != "" && from != to {
		if s, ok := economics.ModelSwapSavingsUSD(cfg, records, from, to, now); ok && s > 0 {
			swapUSD = s
		}
	}

	// Plan-subsidy multiplier + free/subsidized value (#27): list-price value of
	// the last 30 days of Claude usage over the flat monthly plan cost, plus the
	// dollars/tokens above the flat fee that are effectively FREE (computed live).
	var planMult float64
	var subsidy economics.SubsidyResult
	claudeMonth := data.FilterWindow(claudeRecords(records), registry.Query{Since: now.Add(-economics.MonthSpan)})
	apiListValue := economics.CostOfRecords(cfg, claudeMonth, config.CostOptions{}).TotalUSD
	coveredTokens := data.Summarize(claudeMonth).Total.TotalTokens
	if monthly, ok := claudePlanMonthlyUSD(cfg, det.PlanFor("claude").Tier); ok {
		planCost := economics.ProratedPlanCost(monthly, 30)
		planMult = economics.PlanSubsidyMultiplier(apiListValue, planCost)
		subsidy = economics.PlanSubsidy(apiListValue, planCost, coveredTokens)
	}

	// Tokens saved (#/%): measured cache-read tokens are tokens served from
	// cache rather than reprocessed at full input price — the same basis as
	// CacheUSD. The percentage is that count over all processed tokens (guarded
	// against an empty/first-run set so it is never NaN).
	agg := data.Summarize(records)
	tokensSaved := agg.Total.CacheReadTokens
	var tokensSavedPct float64
	if agg.Total.TotalTokens > 0 {
		tokensSavedPct = float64(tokensSaved) / float64(agg.Total.TotalTokens) * 100
	}

	// Unpriced models: any model in the measured usage the catalog has no price
	// for contributes $0 to every figure above. Surface them so a NEW model's real
	// tokens are never silently costed at $0 without a user-visible flag.
	unpriced := economics.CostOfRecords(cfg, records, config.CostOptions{}).Unpriced

	sav := snapshot.Savings{
		CacheUSD:              cacheUSD,
		PlanSubsidyMultiplier: planMult,
		SubsidizedUSD:         subsidy.USD,
		SubsidizedTokens:      subsidy.Tokens,
		ModelSwapUSD:          swapUSD,
		CompactionUSD:         compactionUSD,
		CompactionPct:         cfg.CompactionSavingsFraction * 100,
		TokensSaved:           tokensSaved,
		TokensSavedPct:        tokensSavedPct,
		TotalUSD:              cacheUSD + compactionUSD, // realized + estimated-realized savings
		UnpricedModels:        unpriced,
		Estimates:             []string{"compaction_usd", "model_swap_usd"},
		Caveats: []string{
			"cache_usd is measured from real cache-read tokens (cache_read × 0.9 × input price)",
			"plan_subsidy_multiplier is computed live = list-price value of 30-day usage ÷ monthly plan cost, not a hardcoded figure",
			"subsidized_usd/subsidized_tokens are the plan-covered usage effectively FREE = max(0, list-price value of 30-day usage − prorated plan fee), computed live",
			"compaction_usd is a CONFIGURABLE ESTIMATE (compaction_savings_fraction of context-write cost)",
			"model_swap_usd is a hypothetical opportunity if the priciest model's work moved to the cheapest model",
			"codex 'cheaper/more efficient' claims are configurable estimates with low confidence",
		},
	}

	// FIX 1 caveat: name the unpriced models so a $0 cost is honestly explained,
	// never silently swallowed. Deterministic (unpriced is sorted + deduped).
	if len(unpriced) > 0 {
		sav.Caveats = append(sav.Caveats, fmt.Sprintf(
			"cost excludes %d unpriced model(s): %s — pricing catalog has no entry",
			len(unpriced), strings.Join(unpriced, ", "),
		))
	}
	// FIX 2 caveat: the hand-maintained price catalog ages. Past the threshold
	// (measured against the injected clock), flag that the numbers may be stale.
	if access := cfg.Provenance.AccessDate.Time; !access.IsZero() && now.Sub(access) > priceStalenessThreshold {
		sav.Caveats = append(sav.Caveats, fmt.Sprintf(
			"model prices last verified %s — may be stale", access.Format("2006-01-02"),
		))
	}
	return sav
}

// claudeRecords returns only the Claude-harness records.
func claudeRecords(records []registry.UsageRecord) []registry.UsageRecord {
	out := make([]registry.UsageRecord, 0, len(records))
	for _, r := range records {
		if r.Harness == "claude" {
			out = append(out, r)
		}
	}
	return out
}

// rating computes the live optimization rating and the compounding tokenomics
// multiplier. The multiplier is a pure function of the ACTIVE-METHOD SET
// (present methods' catalog token multipliers), the usage, and the catalog's
// interaction table (VAL-ECON-002). With no usage the grade is honestly "N/A".
func rating(cfg config.Config, cat *registry.CatalogRegistry, methods []snapshot.MethodStatus, records []registry.UsageRecord, planMultiplier float64) snapshot.Rating {
	agg := data.Summarize(records)
	total := agg.Total.TotalTokens

	// Active methods carry their catalog EFFECTIVE multiplier (the headline
	// tokenomics ×, falling back to TokenMultiplier for entries that predate it);
	// interaction table is projected from catalog incompatibilities (data/config,
	// may be empty).
	multByID := map[string]float64{}
	var table economics.InteractionTable
	for _, rec := range cat.List() {
		multByID[rec.ID] = rec.EffectiveMult()
		for _, other := range rec.IncompatibleWith {
			table.Pairs = append(table.Pairs, economics.MethodInteraction{A: rec.ID, B: other, Kind: economics.Overlap})
		}
	}
	var active []economics.Method
	for _, m := range methods {
		if !m.Present {
			continue
		}
		mult := multByID[m.ID]
		if mult <= 0 {
			mult = 1.0
		}
		active = append(active, economics.Method{ID: m.ID, Multiplier: mult})
	}
	tokMult := economics.MultiplierSet(active, economics.MethodUsage{TotalTokens: total}, table)

	if total == 0 {
		// No usage yet → no honest letter grade; still expose the weighted rubric
		// layout (component weights) and the baseline multiplier.
		components := make([]snapshot.RatingComponent, 0, 5)
		for _, name := range []string{"cache_hit", "model_right_size", "context_hygiene", "batch", "plan_utilization"} {
			if w, ok := cfg.RatingWeights[name]; ok {
				components = append(components, snapshot.RatingComponent{Name: name, Weight: w, Score: 0})
			}
		}
		return snapshot.Rating{Score: 0, Grade: "N/A", TokenomicsMultiplier: tokMult, Components: components}
	}

	res := economics.Score(cfg, economics.RatingInputsFromUsage(cfg, records, planMultiplier))
	components := make([]snapshot.RatingComponent, 0, len(res.Components))
	for _, c := range res.Components {
		components = append(components, snapshot.RatingComponent{Name: c.Name, Weight: c.Weight, Score: c.Score})
	}
	return snapshot.Rating{
		Score:                res.Score,
		Grade:                res.Grade,
		TokenomicsMultiplier: tokMult,
		Components:           components,
	}
}
