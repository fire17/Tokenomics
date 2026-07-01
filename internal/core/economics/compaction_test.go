package economics

import (
	"math"
	"testing"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/registry"
)

// The compaction-at-cap model is anchored to the calibrated auto-compaction
// rationale (docs/multiplier-rationale.md): a 10-turn long session compacted at
// the halfway point retains Σ(1..5)/Σ(1..10) = 15/55 = 3/11 of the accumulated
// context cost, so savings = 8/11 ≈ 0.727 and the multiplier = 11/3 ≈ 3.67. The
// continuous CompactionRetainedFraction must reproduce that anchor EXACTLY at
// capPct=50 and behave sensibly at the 0/100 endpoints.
func TestCompactionRetainedFraction_AnchorAndEndpoints(t *testing.T) {
	if got := CompactionRetainedFraction(50); !approx(got, 3.0/11.0) {
		t.Errorf("retained@50 = %v, want 3/11 (the calibrated 15/55 anchor)", got)
	}
	if got := CompactionRetainedFraction(0); !approx(got, 0) {
		t.Errorf("retained@0 = %v, want 0 (compact immediately)", got)
	}
	if got := CompactionRetainedFraction(100); !approx(got, 1) {
		t.Errorf("retained@100 = %v, want 1 (never compact early)", got)
	}
	// Monotonically increasing in capPct: capping later retains more cost.
	prev := -1.0
	for pct := 0.0; pct <= 100.0; pct += 10 {
		got := CompactionRetainedFraction(pct)
		if got < prev {
			t.Errorf("retained not monotonic at %v%%: %v < %v", pct, got, prev)
		}
		prev = got
	}
}

// The halfway cap must exceed the ">70%" long-session figure the docs cite, and
// the savings fraction must DECREASE as the cap rises (compact earlier ⇒ save
// more). It must also meet or beat the flat config estimate at 50%.
func TestCompactionSavingsFractionAtCap_HalfCapExceeds70(t *testing.T) {
	half := CompactionSavingsFractionAtCap(50)
	if !approx(half, 8.0/11.0) {
		t.Fatalf("savings@50 = %v, want 8/11 (≈0.727)", half)
	}
	if half <= 0.70 {
		t.Errorf("savings@50 = %v, must exceed the >70%% (0.70) long-session figure", half)
	}
	cfg := config.MustDefault()
	if half < cfg.CompactionSavingsFraction {
		t.Errorf("savings@50 = %v, want ≥ flat config estimate %v", half, cfg.CompactionSavingsFraction)
	}
	// Cap earlier saves strictly more than cap later.
	if !(CompactionSavingsFractionAtCap(30) > CompactionSavingsFractionAtCap(60)) {
		t.Errorf("earlier cap must save more: f(30)=%v f(60)=%v",
			CompactionSavingsFractionAtCap(30), CompactionSavingsFractionAtCap(60))
	}
}

// The implied multiplier at the 50% cap must equal the catalog's calibrated
// auto-compaction EffectiveMultiplier (×3.67 = 11/3), tying the parametric seam
// to the seed catalog value.
func TestCompactionMultiplierAtCap_MatchesCatalogAnchor(t *testing.T) {
	if got := CompactionMultiplierAtCap(50); !approx(got, 11.0/3.0) {
		t.Errorf("multiplier@50 = %v, want 11/3 (catalog ×3.67 anchor)", got)
	}
	if got := math.Round(CompactionMultiplierAtCap(50)*100) / 100; got != 3.67 {
		t.Errorf("multiplier@50 rounded = %v, want 3.67", got)
	}
	// Unbounded at a 0% cap ⇒ 0 sentinel (NA), never +Inf.
	if got := CompactionMultiplierAtCap(0); got != 0 {
		t.Errorf("multiplier@0 = %v, want 0 sentinel (NA, not +Inf)", got)
	}
}

// Golden: on the shared fixture (Opus record with 200k cache-creation tokens,
// creation cost = 200k × 6.25 / 1e6 = 1.25) a 50% cap saves creation_cost × 8/11
// dollars and creation_tokens × 8/11 tokens, reusing the same context-write
// basis as CompactionSavingsUSD.
func TestEstimateCompactionCapSavings_Golden(t *testing.T) {
	cfg := config.MustDefault()
	est := EstimateCompactionCapSavings(cfg, fixtureRecords(), 50)

	if !approx(est.SavingsFraction, 8.0/11.0) {
		t.Errorf("fraction = %v, want 8/11", est.SavingsFraction)
	}
	// USD = 1.25 × 8/11 = 10/11 ≈ 0.90909.
	if !approx(est.USD, 10.0/11.0) {
		t.Errorf("USD = %v, want 10/11 (1.25 × 8/11)", est.USD)
	}
	// Tokens = round(200000 × 8/11) = round(145454.54) = 145455.
	if est.Tokens != 145455 {
		t.Errorf("Tokens = %d, want 145455 (round(200000 × 8/11))", est.Tokens)
	}
	// The dollar basis is exactly CompactionSavingsUSD ÷ config-fraction × cap-fraction.
	basis := CompactionSavingsUSD(cfg, fixtureRecords()) / cfg.CompactionSavingsFraction
	if !approx(est.USD, basis*est.SavingsFraction) {
		t.Errorf("USD %v != shared creation basis %v × fraction %v", est.USD, basis, est.SavingsFraction)
	}
}

// VAL-CLAIMS-001: the estimate is COMPUTED and responds to inputs (never a fixed
// figure). A lower cap saves strictly more $/tokens; the cap is clamped to CC's
// honoured 0<pct≤100 range; and no usage yields zero regardless of the fraction.
func TestEstimateCompactionCapSavings_RespondsAndClamps(t *testing.T) {
	cfg := config.MustDefault()
	recs := fixtureRecords()

	early := EstimateCompactionCapSavings(cfg, recs, 30)
	late := EstimateCompactionCapSavings(cfg, recs, 70)
	if !(early.USD > late.USD && early.Tokens > late.Tokens) {
		t.Errorf("earlier cap must save more: early=%+v late=%+v", early, late)
	}

	// capPct>100 clamps to 100 ⇒ no early compaction ⇒ zero saving.
	if over := EstimateCompactionCapSavings(cfg, recs, 150); over.USD != 0 || over.Tokens != 0 {
		t.Errorf("cap>100 must clamp to zero saving, got %+v", over)
	}
	// capPct≤0 clamps to 0 ⇒ full context-write cost avoided.
	full := EstimateCompactionCapSavings(cfg, recs, -5)
	if !approx(full.SavingsFraction, 1) || !approx(full.USD, 1.25) || full.Tokens != 200000 {
		t.Errorf("cap≤0 must save the full creation basis, got %+v", full)
	}

	// No usage ⇒ zero dollars/tokens even though the fraction is positive.
	empty := EstimateCompactionCapSavings(cfg, []registry.UsageRecord{}, 50)
	if empty.USD != 0 || empty.Tokens != 0 {
		t.Errorf("empty usage must be zero, got %+v", empty)
	}
	if empty.SavingsFraction <= 0 {
		t.Errorf("fraction should still be reported for empty usage, got %v", empty.SavingsFraction)
	}
}
