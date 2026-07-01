package economics

import (
	"math"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/data"
	"tokenomics/internal/core/registry"
)

// ratingOrder fixes the component order so callers (and golden tests) can rely
// on a stable, fully-specified rubric layout.
var ratingOrder = []string{"cache_hit", "model_right_size", "context_hygiene", "batch", "plan_utilization"}

// RatingInputs are the normalized signals the weighted optimization rubric
// scores. Token counts feed the cache-hit and context-hygiene ratios directly;
// the three ratios are already in [0,1]; PlanSubsidyMultiplier is scored against
// the configured PlanUtilTarget.
type RatingInputs struct {
	CacheReadTokens       int64
	InputTokens           int64
	CacheCreationTokens   int64
	RightSizeRatio        float64 // 0..1: how close to the cheapest suitable model
	BatchRatio            float64 // 0..1: share of tokens run via the batch API
	PlanSubsidyMultiplier float64
}

// ScoredComponent is one weighted rubric line: its 0–100 score and the points it
// contributes to the overall rating (weight/100 × score).
type ScoredComponent struct {
	Name         string  `json:"name"`
	Weight       float64 `json:"weight"`
	Score        float64 `json:"score"`
	Contribution float64 `json:"contribution"`
}

// RatingResult is the overall optimization rating: a 0–100 score, its A–F grade,
// and the per-component breakdown in ratingOrder.
type RatingResult struct {
	Score      int               `json:"score"`
	Grade      string            `json:"grade"`
	Components []ScoredComponent `json:"components"`
}

// pct returns 100×a/(a+b), or 0 when the denominator is zero.
func pct(a, b int64) float64 {
	d := a + b
	if d <= 0 {
		return 0
	}
	return 100 * float64(a) / float64(d)
}

// clamp01 bounds x to [0,1].
func clamp01(x float64) float64 {
	if x < 0 {
		return 0
	}
	if x > 1 {
		return 1
	}
	return x
}

// Score computes the weighted optimization rating from inputs, reading the
// component weights and A–F thresholds from config (no magic numbers in logic,
// AGENTS.md rule #5). Each component is scored 0–100:
//
//   - cache_hit:        100 × cache_read / (cache_read + input)
//   - model_right_size: 100 × RightSizeRatio
//   - context_hygiene:  100 × cache_read / (cache_read + cache_creation)
//   - batch:            100 × BatchRatio
//   - plan_utilization: 100 × min(1, PlanSubsidyMultiplier / PlanUtilTarget)
//
// The overall score is Σ (weight/100 × component) over the rubric, rounded to the
// nearest integer, then mapped to a letter grade (VAL-ECON-001).
func Score(cfg config.Config, in RatingInputs) RatingResult {
	target := cfg.PlanUtilTarget
	if target <= 0 {
		target = 1
	}
	scores := map[string]float64{
		"cache_hit":        pct(in.CacheReadTokens, in.InputTokens),
		"model_right_size": 100 * clamp01(in.RightSizeRatio),
		"context_hygiene":  pct(in.CacheReadTokens, in.CacheCreationTokens),
		"batch":            100 * clamp01(in.BatchRatio),
		"plan_utilization": 100 * clamp01(in.PlanSubsidyMultiplier/target),
	}

	components := make([]ScoredComponent, 0, len(ratingOrder))
	total := 0.0
	for _, name := range ratingOrder {
		w, ok := cfg.RatingWeights[name]
		if !ok {
			continue
		}
		s := scores[name]
		contribution := w / 100 * s
		total += contribution
		components = append(components, ScoredComponent{Name: name, Weight: w, Score: s, Contribution: contribution})
	}

	// Grade is derived from the SAME rounded integer Score so the two can never
	// disagree at a threshold boundary (e.g. total 89.5 → Score 90 → grade A, not
	// a B computed from the unrounded 89.5).
	score := int(math.Round(total))
	return RatingResult{
		Score:      score,
		Grade:      Grade(float64(score), cfg.RatingThresholds),
		Components: components,
	}
}

// RatingInputsFromUsage derives the rubric inputs from real usage and config.
// RightSizeRatio is the cheapest input price among the models used divided by the
// token-weighted average input price (1.0 when everything already runs on the
// cheapest model). BatchRatio is 0 — batch usage is not observable from the logs,
// so it honestly scores 0 rather than inflating the rating. PlanSubsidyMultiplier
// is supplied by the caller (computed live from usage and plan cost).
func RatingInputsFromUsage(cfg config.Config, records []registry.UsageRecord, planMultiplier float64) RatingInputs {
	agg := data.Summarize(records)
	in := RatingInputs{
		CacheReadTokens:       agg.Total.CacheReadTokens,
		InputTokens:           agg.Total.InputTokens,
		CacheCreationTokens:   agg.Total.CacheCreationTokens,
		PlanSubsidyMultiplier: planMultiplier,
		RightSizeRatio:        rightSizeRatio(cfg, records),
	}
	return in
}

// rightSizeRatio returns cheapestInputPrice / tokenWeightedAvgInputPrice over the
// priced models present in records, in (0,1]. Zero when no model is priced.
func rightSizeRatio(cfg config.Config, records []registry.UsageRecord) float64 {
	type acc struct {
		tokens int64
		price  float64
	}
	byModel := map[string]*acc{}
	for _, r := range records {
		p := inputPriceUSD(cfg, r.Model, timestampOr(r.Timestamp))
		if p <= 0 {
			continue
		}
		a := byModel[r.Model]
		if a == nil {
			a = &acc{price: p}
			byModel[r.Model] = a
		}
		a.tokens += r.InputTokens + r.OutputTokens
	}
	if len(byModel) == 0 {
		return 0
	}
	cheapest := math.MaxFloat64
	var wsum, tsum float64
	for _, a := range byModel {
		if a.price < cheapest {
			cheapest = a.price
		}
		wsum += a.price * float64(a.tokens)
		tsum += float64(a.tokens)
	}
	if tsum == 0 || wsum == 0 {
		return 1
	}
	avg := wsum / tsum
	if avg == 0 {
		return 1
	}
	return clamp01(cheapest / avg)
}

// timestampOr returns t, or a mid-range fallback when zero, so an undated record
// still resolves a price row.
func timestampOr(t time.Time) time.Time {
	if t.IsZero() {
		return time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	}
	return t
}
