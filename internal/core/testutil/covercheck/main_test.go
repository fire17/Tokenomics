package main

import (
	"strings"
	"testing"
)

func ledger() []target {
	return []target{
		{pkg: "internal/core/safeio", floor: 90, tier: 1},
		{pkg: "internal/core/registry", floor: 70, tier: 1},
		{pkg: "internal/tui", floor: 0, tier: 2},
	}
}

// VAL-TEST-001: a Tier-1 package below its floor flips the gate red; a Tier-2
// package is exempt regardless of its coverage.
func TestEvaluate_FloorViolation(t *testing.T) {
	cov := map[string]float64{
		"internal/core/safeio":   85.0, // below floor 90 → FAIL
		"internal/core/registry": 100.0,
		"internal/tui":           5.0, // Tier-2, exempt
	}
	_, failures := evaluate(ledger(), cov, nil, false, false, "origin/main")
	if len(failures) != 1 || !strings.Contains(failures[0], "safeio") {
		t.Fatalf("want exactly one safeio floor failure, got %v", failures)
	}
}

// VAL-TEST-001: all Tier-1 at/above floor → green.
func TestEvaluate_AllFloorsMet(t *testing.T) {
	cov := map[string]float64{
		"internal/core/safeio":   90.0, // exactly at floor passes
		"internal/core/registry": 70.5,
		"internal/tui":           2.0,
	}
	_, failures := evaluate(ledger(), cov, nil, false, false, "origin/main")
	if len(failures) != 0 {
		t.Fatalf("want no failures, got %v", failures)
	}
}

// VAL-TEST-001: a Tier-1 package with NO coverage produced (build broken) fails
// as MISSING — a broken build cannot sneak past the gate.
func TestEvaluate_MissingTier1Fails(t *testing.T) {
	cov := map[string]float64{"internal/core/registry": 100.0} // safeio absent
	_, failures := evaluate(ledger(), cov, nil, false, false, "origin/main")
	if len(failures) != 1 || !strings.Contains(failures[0], "no coverage produced") {
		t.Fatalf("want a MISSING safeio failure, got %v", failures)
	}
}

// VAL-TEST-002: a Tier-1 package that regresses more than 1.0 pp vs the base ref
// turns the gate red; a drop within 1.0 pp does not.
func TestEvaluate_RatchetDrop(t *testing.T) {
	cov := map[string]float64{
		"internal/core/safeio":   90.0, // was 92.0 → 2.0pp drop → REGRESS
		"internal/core/registry": 99.5, // was 100.0 → 0.5pp drop → within budget
		"internal/tui":           2.0,
	}
	base := map[string]float64{
		"internal/core/safeio":   92.0,
		"internal/core/registry": 100.0,
		"internal/tui":           80.0, // Tier-2 huge drop — exempt from ratchet
	}
	_, failures := evaluate(ledger(), cov, base, true, false, "origin/main")
	if len(failures) != 1 || !strings.Contains(failures[0], "safeio") || !strings.Contains(failures[0], "regressed") {
		t.Fatalf("want exactly one safeio regression, got %v", failures)
	}
}

// VAL-TEST-002: the effective ratchet base is the per-package MAX of the
// origin-measured base and the committed baseline floor. This is what stops the
// gate from silently passing at base 0.0 when origin/main fails to build: the
// baseline floor survives the merge and is enforced.
func TestMergeMaxBase(t *testing.T) {
	measured := map[string]float64{
		"internal/core/safeio": 0.0,  // origin build failed → bootstrap 0.0
		"internal/core/engine": 95.0, // origin measured higher than baseline
	}
	baseline := map[string]float64{
		"internal/core/safeio": 90.0, // committed floor must win over the 0.0
		"internal/core/engine": 92.0,
		"internal/core/data":   91.0, // present only in baseline
	}
	got := mergeMaxBase(measured, baseline)
	want := map[string]float64{
		"internal/core/safeio": 90.0,
		"internal/core/engine": 95.0,
		"internal/core/data":   91.0,
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("mergeMaxBase[%s] = %.1f, want %.1f", k, got[k], v)
		}
	}

	// End-to-end: with the baseline floor as the effective base and enforce=true,
	// a drop below it fails even though the "measured" origin base was 0.0.
	led := []target{{pkg: "internal/core/safeio", floor: 80, tier: 1}}
	cov := map[string]float64{"internal/core/safeio": 88.0} // 88 < 90-1.0 → REGRESS vs baseline
	_, failures := evaluate(led, cov, got, true, true, "origin/main")
	if len(failures) != 1 || !strings.Contains(failures[0], "safeio") {
		t.Fatalf("a drop below the committed baseline floor must fail even when origin base is 0.0, got %v", failures)
	}
}

// VAL-TEST-002: a package absent from the base ref is treated as base 0.0
// (bootstrap) — any positive coverage passes, nothing regresses below what does
// not yet exist.
func TestEvaluate_RatchetBootstrap(t *testing.T) {
	cov := map[string]float64{
		"internal/core/safeio":   90.0,
		"internal/core/registry": 100.0, // brand new — absent from base
	}
	base := map[string]float64{
		"internal/core/safeio": 90.0,
		// registry absent → base 0.0
	}
	_, failures := evaluate(ledger(), cov, base, true, false, "origin/main")
	if len(failures) != 0 {
		t.Fatalf("bootstrap package must pass on first run, got %v", failures)
	}
}
