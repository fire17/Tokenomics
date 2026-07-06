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
		// pinned spotlight (mock / placeholder — details TBD)
		"0shot-distilation": 2.0,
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
		"model-auto-select":     1.3,
		"claude-codex-deferral": 1.3,
		// new no-brainer skills + super-tool entry (from the Creations registry)
		"nexus":           1.10,
		"choreo":          1.02,
		"zenith":          1.15,
		"progress-report": 1.03,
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

// The two extended entries are recalibrated ROUTING levers (model-auto-select ×1.3,
// claude-codex-deferral ×1.3) that attack the same "route work to cheaper compute"
// waste as codex-utilization (×3.36). Carrying the old ×2.0 / ×3.36 and compounding
// all three would triple-count one mechanism (≈×22.6). The catalog flags this via
// claude-codex-deferral's IncompatibleWith, projected into the interaction table as
// Overlap, so MultiplierSet keeps only the strongest lever (VAL-ECON-002). Both stay
// low-confidence (the workload slice is unmeasured, per docs/extended-rec-calibration.md).
func TestExtendedRoutingLevers_OverlapAndConfidence(t *testing.T) {
	cat := DefaultCatalog()

	// (1) The overlap is declared as pairwise catalog data on claude-codex-deferral.
	def, ok := cat.Get("claude-codex-deferral")
	if !ok {
		t.Fatal("catalog missing claude-codex-deferral")
	}
	for _, want := range []string{"codex-utilization", "model-auto-select"} {
		found := false
		for _, other := range def.IncompatibleWith {
			if other == want {
				found = true
			}
		}
		if !found {
			t.Errorf("claude-codex-deferral must flag %q as an overlap; IncompatibleWith=%v", want, def.IncompatibleWith)
		}
	}

	// (2) Both extended levers remain low-confidence.
	for _, id := range []string{"model-auto-select", "claude-codex-deferral"} {
		rec, _ := cat.Get(id)
		if rec.Confidence != "low" {
			t.Errorf("%s confidence = %q, want low", id, rec.Confidence)
		}
	}

	// (3) Project the catalog incompatibilities into the interaction table exactly as
	// the engine/TUI do, then confirm the weaker lever is suppressed: codex-utilization
	// (×3.36) + claude-codex-deferral (×1.3) active compounds to ×3.36 (deferral
	// suppressed to ×1), NOT the naive ×3.36 × ×1.3 = ×4.368.
	var table economics.InteractionTable
	eff := map[string]float64{}
	for _, rec := range cat.List() {
		eff[rec.ID] = rec.EffectiveMult()
		for _, other := range rec.IncompatibleWith {
			table.Pairs = append(table.Pairs, economics.MethodInteraction{A: rec.ID, B: other, Kind: economics.Overlap})
		}
	}
	active := []economics.Method{
		{ID: "codex-utilization", Multiplier: eff["codex-utilization"]},
		{ID: "claude-codex-deferral", Multiplier: eff["claude-codex-deferral"]},
	}
	got := economics.MultiplierSet(active, economics.MethodUsage{TotalTokens: 1_000_000}, table)
	if !approxEff(got, 3.36) {
		t.Errorf("overlap not honored: codex-utilization + claude-codex-deferral compounded to ×%.4f, want ×3.36 (weaker lever suppressed, not ×4.368)", got)
	}
}
