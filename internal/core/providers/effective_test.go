package providers

import (
	"math"
	"testing"

	"tokenomics/internal/core/economics"
)

func approxEff(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

// Every catalog recommendation now carries a CALIBRATED EffectiveMultiplier plus a
// saved Formula and Rationale — the 4 originally-confirmed values and the 11 that
// were calibrated from the feel-test research. No entry is left at the old
// "TBD — pending user calibration" placeholder.
func TestDefaultCatalog_EffectiveMultipliers(t *testing.T) {
	cat := DefaultCatalog()

	// The exact calibrated effective multiplier every recommendation must carry.
	want := map[string]float64{
		// originally-confirmed
		"plan-arbitrage":    40,
		"codex-utilization": 3.36,
		"auto-compaction":   3.67,
		"cship":             1.10,
		// calibrated from research (feel-test round B1)
		"ponytail":              1.12,
		"caveman":               1.04,
		"semble":                1.08,
		"headroom":              1.16,
		"codebase-memory-mcp":   1.10,
		"deepwiki-rs":           1.04,
		"agent-reach":           1.03,
		"no-mistakes-pipeline":  1.02,
		"babysitter":            1.08,
		"model-auto-select":     2.0,
		"claude-codex-deferral": 3.36,
	}

	// Every want key exists in the catalog with the expected value + saved
	// derivation, and no placeholder formula remains anywhere.
	seen := map[string]bool{}
	for id, w := range want {
		rec, ok := cat.Get(id)
		if !ok {
			t.Fatalf("catalog missing %q", id)
		}
		seen[id] = true
		if !approxEff(rec.EffectiveMultiplier, w) {
			t.Errorf("%s EffectiveMultiplier = %v, want %v", id, rec.EffectiveMultiplier, w)
		}
		if !approxEff(rec.EffectiveMult(), w) {
			t.Errorf("%s EffectiveMult() = %v, want %v", id, rec.EffectiveMult(), w)
		}
		if rec.Formula == "" || rec.Rationale == "" {
			t.Errorf("%s must carry a saved Formula and Rationale (got formula=%q rationale=%q)", id, rec.Formula, rec.Rationale)
		}
		if rec.Formula == "TBD — pending user calibration" {
			t.Errorf("%s must not carry the old placeholder formula", id)
		}
	}

	// The want map is exhaustive: every catalog entry is calibrated (so a newly
	// added entry forces an explicit calibration here rather than silently
	// shipping a placeholder), and none still reads "TBD".
	for _, rec := range cat.List() {
		if !seen[rec.ID] {
			t.Errorf("catalog entry %q has no calibrated expectation — add it to want", rec.ID)
		}
		if rec.Formula == "TBD — pending user calibration" {
			t.Errorf("%s still carries the TBD placeholder formula", rec.ID)
		}
		if rec.EffectiveMult() <= 0 {
			t.Errorf("%s has no usable effective multiplier", rec.ID)
		}
	}
}

// Golden compounding (VAL-ECON-002), RECOMPUTED from the new EffectiveMultipliers:
// with plan-arbitrage (×40), codex-utilization (×3.36) and cship (×1.10) active and
// no flagged incompatibilities among them, the compounding multiplier is the plain
// product:
//
//	40 × 3.36 × 1.10 = 147.84
//
// This is the arithmetic behind the engine's tokenomics multiplier when those three
// methods are the detected/active set.
func TestEffectiveMultipliers_CompoundToGolden(t *testing.T) {
	cat := DefaultCatalog()
	eff := func(id string) float64 {
		r, ok := cat.Get(id)
		if !ok {
			t.Fatalf("catalog missing %q", id)
		}
		return r.EffectiveMult()
	}

	active := []economics.Method{
		{ID: "plan-arbitrage", Multiplier: eff("plan-arbitrage")},
		{ID: "codex-utilization", Multiplier: eff("codex-utilization")},
		{ID: "cship", Multiplier: eff("cship")},
	}
	got := economics.MultiplierSet(active, economics.MethodUsage{TotalTokens: 1_000_000}, economics.InteractionTable{})

	const want = 40.0 * 3.36 * 1.10 // = 147.84
	if !approxEff(got, want) {
		t.Errorf("compounded EffectiveMultiplier = %v, want %v (40 × 3.36 × 1.10)", got, want)
	}
	if !approxEff(want, 147.84) {
		t.Fatalf("golden arithmetic drifted: 40×3.36×1.10 = %v, expected 147.84", want)
	}
}
