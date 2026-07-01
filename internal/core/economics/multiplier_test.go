package economics

import "testing"

// hasUsage is a non-zero usage signal so MultiplierSet is past its zero-usage gate.
var hasUsage = MethodUsage{TotalTokens: 1_000_000}

// VAL-ECON-002: the multiplier is a pure function of (active methods, usage,
// interaction table) — baseline ×1, independent methods compound, flagged pairs
// adjust the product, and any mock set is evaluable.
func TestMultiplierSet_Golden(t *testing.T) {
	// Empty active set → baseline ×1.
	if got := MultiplierSet(nil, hasUsage, InteractionTable{}); !approx(got, 1.0) {
		t.Errorf("empty set = %v, want 1.0", got)
	}

	// Two independent methods (×2 and ×1.5) compound → ×3.
	two := []Method{{ID: "a", Multiplier: 2.0}, {ID: "b", Multiplier: 1.5}}
	if got := MultiplierSet(two, hasUsage, InteractionTable{}); !approx(got, 3.0) {
		t.Errorf("independent compound = %v, want 3.0", got)
	}

	// A flagged overlapping pair suppresses the weaker → ×2 (NOT the naive ×3).
	overlap := NewInteractionTable(MethodInteraction{A: "a", B: "b", Kind: Overlap})
	if got := MultiplierSet(two, hasUsage, overlap); !approx(got, 2.0) {
		t.Errorf("overlap adjusted = %v, want 2.0 (not naive 3.0)", got)
	}

	// A diminishing pair scales the weaker's excess-over-1 by the factor:
	// b's 1.5 → 1 + (1.5−1)×0.5 = 1.25, so 2×1.25 = 2.5.
	dim := NewInteractionTable(MethodInteraction{A: "a", B: "b", Kind: Diminishing, Factor: 0.5})
	if got := MultiplierSet(two, hasUsage, dim); !approx(got, 2.5) {
		t.Errorf("diminishing adjusted = %v, want 2.5", got)
	}

	// An arbitrary mock set returns a distinct multiplier: 1.2×1.3×1.1 = 1.716.
	mock := []Method{{ID: "x", Multiplier: 1.2}, {ID: "y", Multiplier: 1.3}, {ID: "z", Multiplier: 1.1}}
	if got := MultiplierSet(mock, hasUsage, InteractionTable{}); !approx(got, 1.716) {
		t.Errorf("mock set = %v, want 1.716", got)
	}
}

// Usage is a genuine input: with zero total tokens there is nothing to optimize,
// so even active methods yield the baseline ×1.
func TestMultiplierSet_ZeroUsageIsBaseline(t *testing.T) {
	active := []Method{{ID: "a", Multiplier: 2.0}, {ID: "b", Multiplier: 1.5}}
	if got := MultiplierSet(active, MethodUsage{TotalTokens: 0}, InteractionTable{}); !approx(got, 1.0) {
		t.Errorf("zero usage = %v, want 1.0 (usage is a real input)", got)
	}
	if got := MultiplierSet(active, hasUsage, InteractionTable{}); approx(got, 1.0) {
		t.Error("non-zero usage should let methods compound (>1)")
	}
}

// Regression (bug #6, VAL-ECON-002): when a method is the weaker member of both
// an Incompatible pair and a Diminishing pair, severity precedence
// (Incompatible > Overlap > Diminishing) must make Incompatible win regardless of
// pair order — a Diminishing pair can never undo the Incompatible suppression.
func TestMultiplierSet_SeverityPrecedence(t *testing.T) {
	// b (1.5) is the weaker member of both (a,b) and (b,c).
	methods := []Method{{ID: "a", Multiplier: 2.0}, {ID: "b", Multiplier: 1.5}, {ID: "c", Multiplier: 3.0}}
	incompat := MethodInteraction{A: "a", B: "b", Kind: Incompatible}
	dim := MethodInteraction{A: "b", B: "c", Kind: Diminishing, Factor: 0.5}
	// Incompatible suppresses b→×1: a×b×c = 2.0×1.0×3.0 = 6.0.
	// The bug (Diminishing clobbers) would give 2.0×1.25×3.0 = 7.5.
	for _, order := range [][]MethodInteraction{{incompat, dim}, {dim, incompat}} {
		got := MultiplierSet(methods, hasUsage, NewInteractionTable(order...))
		if !approx(got, 6.0) {
			t.Errorf("pair order %v: multiplier = %v, want 6.0 (Incompatible wins over Diminishing)", order, got)
		}
	}
}

// Result is independent of method and table input ordering.
func TestMultiplierSet_OrderIndependent(t *testing.T) {
	m1 := []Method{{ID: "a", Multiplier: 2.0}, {ID: "b", Multiplier: 1.5}}
	m2 := []Method{{ID: "b", Multiplier: 1.5}, {ID: "a", Multiplier: 2.0}}
	t1 := NewInteractionTable(MethodInteraction{A: "a", B: "b", Kind: Overlap})
	t2 := NewInteractionTable(MethodInteraction{A: "b", B: "a", Kind: Overlap})
	if !approx(MultiplierSet(m1, hasUsage, t1), MultiplierSet(m2, hasUsage, t2)) {
		t.Error("multiplier depends on input ordering")
	}
}
