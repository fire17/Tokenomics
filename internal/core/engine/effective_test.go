package engine

import (
	"math"
	"testing"

	"tokenomics/internal/core/snapshot"
)

func effTestCatalog() []snapshot.CatalogEntry {
	return []snapshot.CatalogEntry{
		{ID: "a", TokenMultiplier: 2.0},
		{ID: "b", TokenMultiplier: 1.5},
		{ID: "c", TokenMultiplier: 1.5, IncompatibleWith: []string{"a"}}, // weaker → suppressed when a active
	}
}

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// R3: EffectiveMultiplier is the set-parameterizable seam — it recomputes the
// compounding × for ANY active-ID set, reusing MultiplierSet (baseline ×1, methods
// compound, flagged pairs adjusted).
func TestEffectiveMultiplier_SetParameterizable(t *testing.T) {
	cat := effTestCatalog()
	const usage = 1_000_000

	if got := EffectiveMultiplier(cat, map[string]bool{}, usage); !approx(got, 1.0) {
		t.Errorf("empty set = %v, want baseline ×1", got)
	}
	if got := EffectiveMultiplier(cat, map[string]bool{"a": true}, usage); !approx(got, 2.0) {
		t.Errorf("{a} = %v, want ×2.0", got)
	}
	if got := EffectiveMultiplier(cat, map[string]bool{"a": true, "b": true}, usage); !approx(got, 3.0) {
		t.Errorf("{a,b} = %v, want ×3.0 (compounded)", got)
	}
	// Zero usage → baseline regardless of the active set.
	if got := EffectiveMultiplier(cat, map[string]bool{"a": true, "b": true}, 0); !approx(got, 1.0) {
		t.Errorf("zero usage = %v, want baseline ×1", got)
	}
	// Flagged pair honored: {a,c} suppresses the weaker c → ×2.0, not the naive ×3.0.
	if got := EffectiveMultiplier(cat, map[string]bool{"a": true, "c": true}, usage); !approx(got, 2.0) {
		t.Errorf("{a,c} = %v, want ×2.0 (overlap suppresses weaker c)", got)
	}
}

// R3: dropping a rec from the active set drops its multiplier from the recomputed ×.
func TestEffectiveMultiplier_DropRecDropsMultiplier(t *testing.T) {
	cat := effTestCatalog()
	const usage = 1_000_000
	with := EffectiveMultiplier(cat, map[string]bool{"a": true, "b": true}, usage)
	without := EffectiveMultiplier(cat, map[string]bool{"b": true}, usage)
	if !(without < with) {
		t.Errorf("removing rec a should lower the ×: with=%v without=%v", with, without)
	}
	if !approx(without, 1.5) {
		t.Errorf("{b} = %v, want ×1.5", without)
	}
}

// EffectiveMonthlySavingsUSD prices a multiplier lift, and is 0 with no upside.
func TestEffectiveMonthlySavingsUSD(t *testing.T) {
	if got := EffectiveMonthlySavingsUSD(2.0, 4.0, 100); !approx(got, 50) {
		t.Errorf("2→4 at $100 = %v, want $50", got)
	}
	if got := EffectiveMonthlySavingsUSD(4.0, 2.0, 100); got != 0 {
		t.Errorf("downgrade = %v, want 0 (no saving)", got)
	}
	if got := EffectiveMonthlySavingsUSD(2.0, 4.0, 0); got != 0 {
		t.Errorf("no spend = %v, want 0", got)
	}
}
