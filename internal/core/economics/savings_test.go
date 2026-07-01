package economics

import (
	"testing"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/registry"
)

// fixtureRecords is the single fixed fixture the ECON-001 savings goldens are
// computed against: one Opus 4.8 record at 2026-07-01 with known per-type tokens.
func fixtureRecords() []registry.UsageRecord {
	return []registry.UsageRecord{{
		Harness: "claude", Model: "claude-opus-4-8", Timestamp: at,
		InputTokens: 1_000_000, OutputTokens: 1_000_000,
		CacheReadTokens:       500_000,
		CacheCreation5mTokens: 200_000, CacheCreationTokens: 200_000,
		TotalTokens: 2_700_000,
	}}
}

// VAL-ECON-001: each savings figure equals its hand-computed oracle, asserted
// independently (not just a combined total).
func TestSavings_Golden(t *testing.T) {
	cfg := config.MustDefault()
	recs := fixtureRecords()

	// Cache $saved = cache_read × 0.9 × price_in = 500,000 × 0.9 × 5 / 1e6 = 2.25.
	if got := CacheSavingsUSD(cfg, recs); !approx(got, 2.25) {
		t.Errorf("cache savings = %v, want 2.25", got)
	}

	// Model-swap Opus→Haiku on the fixture's billable tokens
	//   Opus:  1e6×5 + 1e6×25 + 5e5×0.5 + 2e5×6.25 /1e6 = 31.50
	//   Haiku: 1e6×1 + 1e6×5  + 5e5×0.1 + 2e5×1.25 /1e6 =  6.30
	//   savings = 31.50 − 6.30 = 25.20
	swap, ok := ModelSwapSavingsUSD(cfg, recs, "claude-opus-4-8", "claude-haiku-4-5", at)
	if !ok || !approx(swap, 25.2) {
		t.Errorf("model-swap savings = %v (ok=%v), want 25.2", swap, ok)
	}

	// Compaction savings (estimate) = cache-creation cost × 0.7
	//   creation cost = 2e5 × 6.25 / 1e6 = 1.25 → × 0.7 = 0.875.
	if got := CompactionSavingsUSD(cfg, recs); !approx(got, 0.875) {
		t.Errorf("compaction savings = %v, want 0.875", got)
	}

	// Plan-subsidy multiplier = api_list_value ÷ prorated plan cost.
	// api_list_value = full list cost of the fixture = 31.50 (Opus record).
	// Max-20x plan = $200/mo, full-month window → prorated = 200.
	apiList := CostOfRecords(cfg, recs, config.CostOptions{}).TotalUSD
	if !approx(apiList, 31.5) {
		t.Fatalf("fixture list value = %v, want 31.5", apiList)
	}
	planCost := ProratedPlanCost(cfg.Plans["claude_max20x"], 30)
	if !approx(planCost, 200) {
		t.Fatalf("prorated plan cost = %v, want 200", planCost)
	}
	if got := PlanSubsidyMultiplier(apiList, planCost); !approx(got, 31.5/200) {
		t.Errorf("plan-subsidy multiplier = %v, want %v", got, 31.5/200)
	}
}

// VAL-ECON-001: the weighted optimization rating and its A–F grade equal the
// hand-computed oracle, asserting EACH component independently.
func TestRating_Golden(t *testing.T) {
	cfg := config.MustDefault()
	in := RatingInputs{
		CacheReadTokens:       800_000,
		InputTokens:           200_000,
		CacheCreationTokens:   200_000,
		RightSizeRatio:        0.85,
		BatchRatio:            0.40,
		PlanSubsidyMultiplier: 8, // target 10
	}
	r := Score(cfg, in)

	// Component scores (0–100):
	wantComp := map[string]float64{
		"cache_hit":        80, // 100×800/(800+200)
		"model_right_size": 85, // 100×0.85
		"context_hygiene":  80, // 100×800/(800+200)
		"batch":            40, // 100×0.40
		"plan_utilization": 80, // 100×min(1, 8/10)
	}
	if len(r.Components) != 5 {
		t.Fatalf("components = %d, want 5", len(r.Components))
	}
	for _, c := range r.Components {
		if !approx(c.Score, wantComp[c.Name]) {
			t.Errorf("component %q score = %v, want %v", c.Name, c.Score, wantComp[c.Name])
		}
	}
	// Overall = 0.3×80 + 0.2×85 + 0.2×80 + 0.15×40 + 0.15×80
	//         = 24 + 17 + 16 + 6 + 12 = 75 → grade C.
	if r.Score != 75 {
		t.Errorf("overall score = %d, want 75", r.Score)
	}
	if r.Grade != "C" {
		t.Errorf("grade = %q, want C", r.Grade)
	}
}

// Regression (bug #5, VAL-ECON-001): cache savings use each model's CONFIGURED
// cache_read price, not a hardcoded 0.9 (= assume cache_read == 0.1× input).
// Here cache_read is 0.4× input, so savings must reflect (price_in − price_cache).
func TestCacheSavings_UsesConfiguredCacheReadPrice(t *testing.T) {
	cfg := config.Config{
		Models: []config.Model{{
			Name:     "cfg-cache-model",
			Provider: "test",
			Prices: []config.ModelPrice{{
				Effective:        config.NewDate(2020, time.January, 1),
				InputPerMTok:     10,
				CacheReadPerMTok: 4, // 0.4× input, deliberately NOT the assumed 0.1×
			}},
		}},
	}
	recs := []registry.UsageRecord{{
		Harness: "claude", Model: "cfg-cache-model", Timestamp: at,
		CacheReadTokens: 1_000_000,
	}}
	// saved = 1e6 × (10 − 4) / 1e6 = 6.0. The old 0.9× form would give 9.0.
	if got := CacheSavingsUSD(cfg, recs); !approx(got, 6.0) {
		t.Errorf("cache savings = %v, want 6.0 (uses configured cache_read price, not 0.9×input)", got)
	}
}

// Regression (bug #3, VAL-ECON-001): the letter Grade is derived from the ROUNDED
// integer Score, so the two never disagree at a threshold boundary. A weighted
// total of 89.5 rounds to Score 90 → grade A (not a B from the unrounded 89.5).
func TestRating_GradeConsistentWithRoundedScore(t *testing.T) {
	cfg := config.MustDefault()
	in := RatingInputs{
		CacheReadTokens:       850_000,
		InputTokens:           150_000, // cache_hit        = 85
		CacheCreationTokens:   0,        // context_hygiene  = 100
		RightSizeRatio:        1.0,      // model_right_size = 100
		BatchRatio:            1.0,      // batch            = 100
		PlanSubsidyMultiplier: 6,        // plan_util        = 100×min(1,6/10) = 60
	}
	// total = 0.3×85 + 0.2×100 + 0.2×100 + 0.15×100 + 0.15×60 = 89.5 → round 90.
	r := Score(cfg, in)
	if r.Score != 90 {
		t.Fatalf("Score = %d, want 90 (round(89.5))", r.Score)
	}
	if r.Grade != "A" {
		t.Errorf("Grade = %q, want A (from rounded Score 90, not unrounded 89.5→B)", r.Grade)
	}
	// Invariant: the reported grade always equals the grade of the rounded Score.
	if r.Grade != Grade(float64(r.Score), cfg.RatingThresholds) {
		t.Errorf("Grade %q disagrees with Grade(Score=%d)", r.Grade, r.Score)
	}
}

// VAL-CLAIMS-001: the plan multiplier is COMPUTED, not hardcoded — different
// usage value or plan cost yields a different multiplier (responds to inputs).
func TestPlanSubsidyMultiplier_RespondsToInputs(t *testing.T) {
	// Same value, different plan cost → different multiplier.
	if PlanSubsidyMultiplier(8000, 200) == PlanSubsidyMultiplier(8000, 100) {
		t.Error("multiplier ignored plan cost")
	}
	// Same plan, different value → different multiplier.
	if PlanSubsidyMultiplier(8000, 200) == PlanSubsidyMultiplier(4000, 200) {
		t.Error("multiplier ignored usage value")
	}
	// The figures are honest ratios, not a hardcoded 40×.
	if got := PlanSubsidyMultiplier(8000, 200); !approx(got, 40) {
		t.Errorf("8000/200 = %v, want 40", got)
	}
	if got := PlanSubsidyMultiplier(4000, 200); !approx(got, 20) {
		t.Errorf("4000/200 = %v, want 20", got)
	}
}

// #27 (VAL-CLAIMS-001): the flat-plan subsidy equals its hand-computed oracle —
// the list value above the flat fee is FREE (USD), and the free-token count is
// the covered tokens scaled by that free-value share; both floored at 0.
func TestPlanSubsidy_Golden(t *testing.T) {
	// list value 8000, flat fee 200, 10,000,000 covered tokens.
	// freeUSD = 8000 − 200 = 7800; frac = 7800/8000 = 0.975 → tokens = 9,750,000.
	got := PlanSubsidy(8000, 200, 10_000_000)
	if !approx(got.USD, 7800) {
		t.Errorf("subsidized USD = %v, want 7800", got.USD)
	}
	if got.Tokens != 9_750_000 {
		t.Errorf("subsidized tokens = %d, want 9750000", got.Tokens)
	}

	// Floored at 0 when the flat fee already exceeds the usage's list value:
	// a single small window has not yet "paid off" the monthly plan.
	if z := PlanSubsidy(50, 200, 1_000_000); z.USD != 0 || z.Tokens != 0 {
		t.Errorf("subsidy below fee = %+v, want zero (never negative)", z)
	}
	// Zero (not NaN/panic) when nothing is priced — guards the divide.
	if z := PlanSubsidy(0, 200, 1_000_000); z.USD != 0 || z.Tokens != 0 {
		t.Errorf("subsidy with no list value = %+v, want zero", z)
	}

	// Responds to inputs (not hardcoded): more usage value → more subsidy.
	small := PlanSubsidy(400, 200, 1_000_000)
	big := PlanSubsidy(4000, 200, 10_000_000)
	if !(big.USD > small.USD && big.Tokens > small.Tokens) {
		t.Errorf("subsidy must grow with usage: small=%+v big=%+v", small, big)
	}
}

// RatingInputsFromUsage derives sane inputs from real records: a single priced
// model is perfectly right-sized (ratio 1) and batch is honestly 0.
func TestRatingInputsFromUsage(t *testing.T) {
	cfg := config.MustDefault()
	in := RatingInputsFromUsage(cfg, fixtureRecords(), 12.5)
	if !approx(in.RightSizeRatio, 1.0) {
		t.Errorf("single-model right-size ratio = %v, want 1.0", in.RightSizeRatio)
	}
	if in.BatchRatio != 0 {
		t.Errorf("batch ratio = %v, want 0 (not observable from logs)", in.BatchRatio)
	}
	if in.CacheReadTokens != 500_000 || in.InputTokens != 1_000_000 {
		t.Errorf("token inputs = %d/%d, want 500000/1000000", in.CacheReadTokens, in.InputTokens)
	}
	if in.PlanSubsidyMultiplier != 12.5 {
		t.Errorf("plan multiplier passthrough = %v, want 12.5", in.PlanSubsidyMultiplier)
	}
}
