package economics

import "testing"

// AchievableMultiplier is the plain compounding product of every method (the
// ceiling), honoring usage gating.
func TestAchievableMultiplier(t *testing.T) {
	all := []Method{{ID: "a", Multiplier: 2}, {ID: "b", Multiplier: 3}, {ID: "c", Multiplier: 1.5}}
	usage := MethodUsage{TotalTokens: 100}
	if got := AchievableMultiplier(all, usage, InteractionTable{}); !approx(got, 9.0) {
		t.Errorf("achievable = %v, want 9.0 (2×3×1.5)", got)
	}
	// Zero usage → baseline ×1 no matter the methods.
	if got := AchievableMultiplier(all, MethodUsage{TotalTokens: 0}, InteractionTable{}); !approx(got, 1.0) {
		t.Errorf("achievable with no usage = %v, want 1.0", got)
	}
}

// BestAddition picks the inactive method whose activation yields the largest
// resulting compounding multiplier (which is exactly the largest projected
// monthly-$ gain for a fixed baseline).
func TestBestAddition_PicksLargestResultingMultiplier(t *testing.T) {
	active := []Method{{ID: "a", Multiplier: 2}}
	inactive := []Method{{ID: "b", Multiplier: 3}, {ID: "c", Multiplier: 1.5}}
	usage := MethodUsage{TotalTokens: 100}

	cand, ok := BestAddition(active, inactive, usage, InteractionTable{})
	if !ok {
		t.Fatal("expected a next-best candidate")
	}
	if cand.ID != "b" {
		t.Errorf("best addition = %q, want b (2×3=6 beats 2×1.5=3)", cand.ID)
	}
	if !approx(cand.NewMultiplier, 6.0) {
		t.Errorf("projected multiplier = %v, want 6.0", cand.NewMultiplier)
	}
}

// With no usage nothing strictly increases the baseline, so there is no
// next-best candidate — the honest zero state.
func TestBestAddition_NoUsageNoCandidate(t *testing.T) {
	active := []Method{{ID: "a", Multiplier: 2}}
	inactive := []Method{{ID: "b", Multiplier: 3}}
	if _, ok := BestAddition(active, inactive, MethodUsage{TotalTokens: 0}, InteractionTable{}); ok {
		t.Error("no candidate should be returned when there is no usage")
	}
	if _, ok := BestAddition(active, nil, MethodUsage{TotalTokens: 100}, InteractionTable{}); ok {
		t.Error("no candidate should be returned when nothing is inactive")
	}
}

// A candidate flagged as overlapping a STRONGER active method is suppressed: its
// marginal multiplier is honored (the weaker member drops to ×1), not the naive
// product — and when it therefore adds nothing it is not offered at all.
func TestBestAddition_HonorsOverlap(t *testing.T) {
	usage := MethodUsage{TotalTokens: 100}
	overlap := NewInteractionTable(MethodInteraction{A: "a", B: "b", Kind: Overlap})

	// active a(×2), add overlapping b(×3): b is stronger so a is suppressed →
	// {a:1, b:3} = 3.0, not 2×3=6. Still a strict increase over current 2.0.
	cand, ok := BestAddition([]Method{{ID: "a", Multiplier: 2}}, []Method{{ID: "b", Multiplier: 3}}, usage, overlap)
	if !ok || cand.ID != "b" || !approx(cand.NewMultiplier, 3.0) {
		t.Errorf("overlap add = %+v ok=%v, want b at 3.0 (suppressed product)", cand, ok)
	}

	// active b(×3), add overlapping a(×2): a is weaker so it is suppressed → the
	// multiplier stays 3.0, no strict increase → not offered.
	if _, ok := BestAddition([]Method{{ID: "b", Multiplier: 3}}, []Method{{ID: "a", Multiplier: 2}}, usage, overlap); ok {
		t.Error("a fully-suppressed candidate must not be offered (no marginal gain)")
	}
}
