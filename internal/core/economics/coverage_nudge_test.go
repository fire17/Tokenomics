package economics

import (
	"testing"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/registry"
)

// TestWeakerID covers all three branches of weakerID: a weaker, b weaker, and
// the tie broken on the lexicographically-later id.
func TestWeakerID(t *testing.T) {
	if got := weakerID("a", 1.0, "b", 2.0); got != "a" {
		t.Errorf("ma<mb: got %q, want a", got)
	}
	if got := weakerID("a", 3.0, "b", 2.0); got != "b" {
		t.Errorf("mb<ma: got %q, want b", got)
	}
	// Equal multipliers → lexicographically-later id wins.
	if got := weakerID("a", 2.0, "b", 2.0); got != "b" {
		t.Errorf("tie: got %q, want b (later id)", got)
	}
	if got := weakerID("b", 2.0, "a", 2.0); got != "b" {
		t.Errorf("tie reversed: got %q, want b (later id)", got)
	}
}

// TestClamp01 covers the below-zero, above-one, and in-range branches.
func TestClamp01(t *testing.T) {
	if got := clamp01(-0.5); got != 0 {
		t.Errorf("clamp01(-0.5) = %v, want 0", got)
	}
	if got := clamp01(1.5); got != 1 {
		t.Errorf("clamp01(1.5) = %v, want 1", got)
	}
	if got := clamp01(0.25); got != 0.25 {
		t.Errorf("clamp01(0.25) = %v, want 0.25", got)
	}
}

// TestPct covers the zero-denominator and normal branches.
func TestPct(t *testing.T) {
	if got := pct(0, 0); got != 0 {
		t.Errorf("pct(0,0) = %v, want 0", got)
	}
	if got := pct(1, 3); !approx(got, 25) {
		t.Errorf("pct(1,3) = %v, want 25", got)
	}
}

// TestTimestampOr covers the zero-time fallback and the pass-through branch.
func TestTimestampOr(t *testing.T) {
	if got := timestampOr(time.Time{}); got.IsZero() {
		t.Errorf("timestampOr(zero) should return a non-zero fallback, got zero")
	}
	if got := timestampOr(at); !got.Equal(at) {
		t.Errorf("timestampOr(at) = %v, want %v", got, at)
	}
}

// TestPlanSubsidyMultiplier covers the zero/negative-plan-cost guard and the
// normal ratio branch.
func TestPlanSubsidyMultiplier(t *testing.T) {
	if got := PlanSubsidyMultiplier(100, 0); got != 0 {
		t.Errorf("zero plan cost: got %v, want 0", got)
	}
	if got := PlanSubsidyMultiplier(100, -5); got != 0 {
		t.Errorf("negative plan cost: got %v, want 0", got)
	}
	if got := PlanSubsidyMultiplier(100, 25); !approx(got, 4) {
		t.Errorf("100/25: got %v, want 4", got)
	}
}

// TestScaleUsage covers scaleUsage (rounding of every token field) directly.
func TestScaleUsage(t *testing.T) {
	u := config.Usage{
		InputTokens:        100,
		OutputTokens:       200,
		CacheReadTokens:    301, // 301*1.5=451.5 → rounds to 452
		CacheWrite5mTokens: 10,
		CacheWrite1hTokens: 20,
	}
	got := scaleUsage(u, 1.5)
	if got.InputTokens != 150 || got.OutputTokens != 300 || got.CacheReadTokens != 452 ||
		got.CacheWrite5mTokens != 15 || got.CacheWrite1hTokens != 30 {
		t.Errorf("scaleUsage(u,1.5) = %+v", got)
	}
}

// TestCrossProviderUnknownModel covers crossProvider's unknown-model guard
// (returns false when either model is not in config).
func TestCrossProviderUnknownModel(t *testing.T) {
	cfg := config.MustDefault()
	if crossProvider(cfg, "no-such-model", "claude-opus-4-8") {
		t.Errorf("unknown `from` model should yield crossProvider=false")
	}
	if crossProvider(cfg, "claude-opus-4-8", "no-such-model") {
		t.Errorf("unknown `to` model should yield crossProvider=false")
	}
}

// TestPriceUSD_UnpricedModel covers the error branch of inputPriceUSD and
// cacheReadPriceUSD (an unknown model is unpriced → 0), and the resulting
// CacheSavingsUSD zero.
func TestPriceUSD_UnpricedModel(t *testing.T) {
	cfg := config.MustDefault()
	if got := inputPriceUSD(cfg, "no-such-model", at); got != 0 {
		t.Errorf("inputPriceUSD(unpriced) = %v, want 0", got)
	}
	if got := cacheReadPriceUSD(cfg, "no-such-model", at); got != 0 {
		t.Errorf("cacheReadPriceUSD(unpriced) = %v, want 0", got)
	}
	// A record on an unpriced model contributes zero to cache savings.
	recs := []registry.UsageRecord{{Model: "no-such-model", Timestamp: at, CacheReadTokens: 1_000_000}}
	if got := CacheSavingsUSD(cfg, recs); got != 0 {
		t.Errorf("CacheSavingsUSD(unpriced) = %v, want 0", got)
	}
}

// TestModelSwapSavings_NotFound covers ModelSwapSavingsUSD's "no records for
// `from`" branch (ok=false).
func TestModelSwapSavings_NotFound(t *testing.T) {
	cfg := config.MustDefault()
	recs := []registry.UsageRecord{{Model: "claude-opus-4-8", Timestamp: at, InputTokens: 1000}}
	if _, ok := ModelSwapSavingsUSD(cfg, recs, "claude-haiku-4-5", "claude-opus-4-8", at); ok {
		t.Errorf("expected ok=false when no records match `from`")
	}
	// Unpriced `to` model → ok=false via the toCost error branch.
	if _, ok := ModelSwapSavingsUSD(cfg, recs, "claude-opus-4-8", "no-such-model", at); ok {
		t.Errorf("expected ok=false when `to` is unpriced")
	}
	// Unpriced `from` model → ok=false via the fromCost error branch.
	badRecs := []registry.UsageRecord{{Model: "no-such-model", Timestamp: at, InputTokens: 1000}}
	if _, ok := ModelSwapSavingsUSD(cfg, badRecs, "no-such-model", "claude-opus-4-8", at); ok {
		t.Errorf("expected ok=false when `from` is unpriced")
	}
}

// TestCompactionSavings_ZeroFraction covers the frac<=0 early return.
func TestCompactionSavings_ZeroFraction(t *testing.T) {
	cfg := config.MustDefault()
	cfg.CompactionSavingsFraction = 0
	if got := CompactionSavingsUSD(cfg, fixtureRecords()); got != 0 {
		t.Errorf("zero fraction: got %v, want 0", got)
	}
}
