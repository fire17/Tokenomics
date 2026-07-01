package economics

import (
	"sort"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/registry"
)

// usageForRecord maps one normalized UsageRecord onto the config.Usage the cost
// formula consumes, honoring each provider's category semantics:
//
//   - Claude: input/output/cache-read/cache-creation are DISJOINT. Cache creation
//     is split into the 5m/1h write tiers; when a record carries only the lumped
//     CacheCreationTokens it is priced at the 5m write tier.
//   - Codex: cached_input (CacheReadTokens) is a SUBSET of InputTokens and
//     reasoning is a SUBSET of OutputTokens. The non-cached input is billed at
//     the input price and the cached input at the (discounted) cache-read price;
//     output already includes reasoning and is billed at the output price.
func usageForRecord(r registry.UsageRecord) config.Usage {
	if r.Harness == "codex" {
		nonCached := r.InputTokens - r.CacheReadTokens
		if nonCached < 0 {
			nonCached = 0
		}
		return config.Usage{
			InputTokens:     nonCached,
			OutputTokens:    r.OutputTokens,
			CacheReadTokens: r.CacheReadTokens,
		}
	}
	write5m := r.CacheCreation5mTokens
	write1h := r.CacheCreation1hTokens
	if write5m == 0 && write1h == 0 {
		write5m = r.CacheCreationTokens // lumped creation → default to the 5m tier
	}
	return config.Usage{
		InputTokens:        r.InputTokens,
		OutputTokens:       r.OutputTokens,
		CacheReadTokens:    r.CacheReadTokens,
		CacheWrite5mTokens: write5m,
		CacheWrite1hTokens: write1h,
	}
}

// RecordCostUSD computes the USD cost of one record: date-aware price lookup at
// the record's timestamp, provider-correct category mapping, and the requested
// modifiers. ok is false (cost 0) when the model has no price row — an unknown
// model degrades gracefully instead of failing the whole rollup.
func RecordCostUSD(cfg config.Config, r registry.UsageRecord, opt config.CostOptions) (float64, bool) {
	cost, err := cfg.CostUSD(r.Model, r.Timestamp, usageForRecord(r), opt)
	if err != nil {
		return 0, false
	}
	return cost, true
}

// CostBreakdown is a categorized USD rollup of a record set. TotalUSD always
// equals the sum of ByProvider (and of ByModel), so the cross-provider total is
// exactly the sum of per-provider costs (VAL-COST-002).
type CostBreakdown struct {
	TotalUSD    float64            `json:"total_usd"`
	ByProvider  map[string]float64 `json:"by_provider"`
	ByHarness   map[string]float64 `json:"by_harness"`
	ByModel     map[string]float64 `json:"by_model"`
	PricedCount int                `json:"priced_count"`
	Unpriced    []string           `json:"unpriced,omitempty"`
}

// CostOfRecords rolls a record set into a CostBreakdown, applying opt uniformly.
// Records whose model has no price are counted in Unpriced (deduped, sorted) and
// contribute 0 rather than aborting the rollup. Provider is taken from the
// config model when known, else the record's harness.
func CostOfRecords(cfg config.Config, records []registry.UsageRecord, opt config.CostOptions) CostBreakdown {
	b := CostBreakdown{
		ByProvider: map[string]float64{},
		ByHarness:  map[string]float64{},
		ByModel:    map[string]float64{},
	}
	unpriced := map[string]bool{}
	for _, r := range records {
		cost, ok := RecordCostUSD(cfg, r, opt)
		if !ok {
			key := r.Model
			if key == "" {
				key = "unknown"
			}
			unpriced[key] = true
			continue
		}
		b.PricedCount++
		b.TotalUSD += cost
		provider := r.Harness
		if m, found := cfg.Model(r.Model); found && m.Provider != "" {
			provider = m.Provider
		}
		b.ByProvider[provider] += cost
		b.ByHarness[r.Harness] += cost
		model := r.Model
		if model == "" {
			model = "unknown"
		}
		b.ByModel[model] += cost
	}
	if len(unpriced) > 0 {
		b.Unpriced = make([]string, 0, len(unpriced))
		for k := range unpriced {
			b.Unpriced = append(b.Unpriced, k)
		}
		sort.Strings(b.Unpriced)
	}
	return b
}
