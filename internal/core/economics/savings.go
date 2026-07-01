package economics

import (
	"math"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/registry"
)

// inputPriceUSD returns the USD price of 1M input tokens for model at time t,
// credit-conversion included (0 when the model is unpriced). It is the "price_in"
// used by the cache-savings formula.
func inputPriceUSD(cfg config.Config, model string, t time.Time) float64 {
	c, err := cfg.CostUSD(model, t, config.Usage{InputTokens: 1_000_000}, config.CostOptions{})
	if err != nil {
		return 0
	}
	return c
}

// cacheReadPriceUSD returns the USD price of 1M cache-READ tokens for model at
// time t, credit-conversion included (0 when the model is unpriced). It is the
// configured cache_read_per_mtok, the price actually paid on a cache hit.
func cacheReadPriceUSD(cfg config.Config, model string, t time.Time) float64 {
	c, err := cfg.CostUSD(model, t, config.Usage{CacheReadTokens: 1_000_000}, config.CostOptions{})
	if err != nil {
		return 0
	}
	return c
}

// CacheSavingsUSD is the dollars saved by cache reads versus paying full input
// price for the same tokens: Σ cache_read × (price_in − price_cache_read) / 1e6
// (date-aware, per model), using each model's CONFIGURED cache_read price rather
// than assuming cache_read == 0.1× input. When a model's cache_read IS 0.1× input
// this reduces to the VAL-ECON-001 form cache_read × 0.9 × price_in.
func CacheSavingsUSD(cfg config.Config, records []registry.UsageRecord) float64 {
	total := 0.0
	for _, r := range records {
		if r.CacheReadTokens <= 0 {
			continue
		}
		pin := inputPriceUSD(cfg, r.Model, r.Timestamp)
		pcache := cacheReadPriceUSD(cfg, r.Model, r.Timestamp)
		total += float64(r.CacheReadTokens) * (pin - pcache) / 1_000_000.0
	}
	return total
}

// creationUsage isolates a record's cache-creation (context-write) tokens.
func creationUsage(r registry.UsageRecord) config.Usage {
	write5m := r.CacheCreation5mTokens
	write1h := r.CacheCreation1hTokens
	if write5m == 0 && write1h == 0 {
		write5m = r.CacheCreationTokens
	}
	return config.Usage{CacheWrite5mTokens: write5m, CacheWrite1hTokens: write1h}
}

// CompactionSavingsUSD is a CONFIGURABLE ESTIMATE (never an asserted claim,
// VAL-CLAIMS-001): the share of context/cache-creation cost avoided when
// auto-compaction keeps the working set lean = cache-creation cost ×
// CompactionSavingsFraction. It is surfaced with a caveat label.
func CompactionSavingsUSD(cfg config.Config, records []registry.UsageRecord) float64 {
	frac := cfg.CompactionSavingsFraction
	if frac <= 0 {
		return 0
	}
	return compactionCreationCostUSD(cfg, records) * frac
}

// compactionCreationCostUSD sums the priced cache-CREATION (context-write) cost
// across records — the basis both compaction-savings estimators scale. It is
// extracted (behavior-preserving) so CompactionSavingsUSD and the cap estimator
// EstimateCompactionCapSavings share ONE creation-cost path rather than forking
// the pricing engine.
func compactionCreationCostUSD(cfg config.Config, records []registry.UsageRecord) float64 {
	creationCost := 0.0
	for _, r := range records {
		c, err := cfg.CostUSD(r.Model, r.Timestamp, creationUsage(r), config.CostOptions{})
		if err != nil {
			continue
		}
		creationCost += c
	}
	return creationCost
}

// ModelSwapSavingsUSD estimates the dollars saved by running the tokens
// currently on model `from` on the cheaper model `to` instead, priced at time t.
// When the two models are different providers the target token counts are scaled
// by the tokenizer ratio (a cross-provider model emits ~ratio× tokens for the
// same text). ok is false when either model is unpriced. Savings may be negative
// if `to` is not actually cheaper for this mix (the caller decides whether to
// surface it).
func ModelSwapSavingsUSD(cfg config.Config, records []registry.UsageRecord, from, to string, t time.Time) (float64, bool) {
	var sum config.Usage
	found := false
	for _, r := range records {
		if r.Model != from {
			continue
		}
		found = true
		u := usageForRecord(r)
		sum.InputTokens += u.InputTokens
		sum.OutputTokens += u.OutputTokens
		sum.CacheReadTokens += u.CacheReadTokens
		sum.CacheWrite5mTokens += u.CacheWrite5mTokens
		sum.CacheWrite1hTokens += u.CacheWrite1hTokens
	}
	if !found {
		return 0, false
	}
	fromCost, err := cfg.CostUSD(from, t, sum, config.CostOptions{})
	if err != nil {
		return 0, false
	}
	target := sum
	if crossProvider(cfg, from, to) && cfg.TokenizerRatio > 0 {
		target = scaleUsage(sum, cfg.TokenizerRatio)
	}
	toCost, err := cfg.CostUSD(to, t, target, config.CostOptions{})
	if err != nil {
		return 0, false
	}
	return fromCost - toCost, true
}

// crossProvider reports whether two models belong to different providers.
func crossProvider(cfg config.Config, a, b string) bool {
	ma, oka := cfg.Model(a)
	mb, okb := cfg.Model(b)
	if !oka || !okb {
		return false
	}
	return ma.Provider != mb.Provider
}

// scaleUsage multiplies each token count by ratio (rounded to the nearest int).
func scaleUsage(u config.Usage, ratio float64) config.Usage {
	scale := func(n int64) int64 { return int64(math.Round(float64(n) * ratio)) }
	return config.Usage{
		InputTokens:        scale(u.InputTokens),
		OutputTokens:       scale(u.OutputTokens),
		CacheReadTokens:    scale(u.CacheReadTokens),
		CacheWrite5mTokens: scale(u.CacheWrite5mTokens),
		CacheWrite1hTokens: scale(u.CacheWrite1hTokens),
	}
}

// ProratedPlanCost prorates a monthly plan price to a window of windowDays
// (30-day month basis).
func ProratedPlanCost(monthlyUSD, windowDays float64) float64 {
	return monthlyUSD * windowDays / 30.0
}

// PlanSubsidyMultiplier is the live plan-arbitrage figure: how many times the
// flat plan cost the API list-price value of the usage is worth
// (= api_list_value ÷ prorated plan cost). It is computed from real inputs, never
// a hardcoded "40x" (VAL-CLAIMS-001); different usage or plan cost yields a
// different multiplier. Returns 0 when the plan cost is unknown/zero.
func PlanSubsidyMultiplier(apiListValueUSD, planCostUSD float64) float64 {
	if planCostUSD <= 0 {
		return 0
	}
	return apiListValueUSD / planCostUSD
}

// SubsidyResult is the free/subsidized value a flat subscription plan delivers
// over a window: USD is the API list-price value of the plan-covered usage that
// the flat fee did NOT pay for, and Tokens is the plan-covered token count that
// free value corresponds to.
type SubsidyResult struct {
	USD    float64 `json:"usd"`
	Tokens int64   `json:"tokens"`
}

// PlanSubsidy computes how much of a flat-plan user's usage is effectively FREE
// (#27). On a subscription plan (e.g. Claude Max) the plan-covered usage would
// cost apiListValueUSD at API list prices, but the user pays only the flat
// planCostUSD; the value above the fee is subsidized:
//
//	USD    = max(0, apiListValueUSD − planCostUSD)
//	Tokens = round(coveredTokens × USD / apiListValueUSD)
//
// The token figure mirrors the dollar formula: it is the share of the covered
// tokens whose list value the flat fee did NOT cover (the "free" tokens). Both
// are floored at 0 — when the flat fee already exceeds the usage's list value
// (or nothing is priced) there is no subsidy yet, never a negative one. It is
// computed from real inputs, never a hardcoded figure (VAL-CLAIMS-001).
func PlanSubsidy(apiListValueUSD, planCostUSD float64, coveredTokens int64) SubsidyResult {
	freeUSD := apiListValueUSD - planCostUSD
	if freeUSD <= 0 || apiListValueUSD <= 0 {
		return SubsidyResult{}
	}
	frac := freeUSD / apiListValueUSD
	return SubsidyResult{
		USD:    freeUSD,
		Tokens: int64(math.Round(float64(coveredTokens) * frac)),
	}
}
