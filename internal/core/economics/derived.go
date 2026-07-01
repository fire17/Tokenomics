package economics

// This file adds the pure-math seams behind the two DERIVED bottom-line metrics
// (NEXT-BEST-ACTION and WASTED-PCT). They are thin, deterministic wrappers over
// MultiplierSet (the VAL-ECON-002 compounding seam), so the same active-set
// scoring drives the current multiplier, the achievable ceiling, and the
// marginal value of activating one more method. Turning a multiplier delta into
// dollars is the engine's job (it owns the measured spend); this package stays
// pure multiplier math over an explicit method set + interaction table.

// Candidate is one inactive method evaluated as an addition to the current
// active set: its ID and the compounding tokenomics multiplier that results from
// activating it on top of that set (baseline ×1, always ≥ the current multiplier
// because activating a method never lowers the product).
type Candidate struct {
	ID            string
	NewMultiplier float64
}

// AchievableMultiplier is the compounding tokenomics multiplier when EVERY
// method in all is active — the ceiling the current active set is measured
// against for WASTED-PCT. It is exactly MultiplierSet over the full set, so it
// honors the interaction table and is 1.0 with zero usage.
func AchievableMultiplier(all []Method, usage MethodUsage, table InteractionTable) float64 {
	return MultiplierSet(all, usage, table)
}

// BestAddition evaluates activating each method in inactive on top of active and
// returns the one whose activation yields the greatest resulting compounding
// multiplier — the next-best lever. Ranking by the resulting multiplier ranks by
// projected monthly-$ gain, because for a fixed baseline spend and current
// multiplier the gain monthlyUSD × (1 − current ÷ new) is strictly increasing in
// new.
//
// ok is false when no inactive method STRICTLY increases the current multiplier:
// an empty candidate list, zero usage (every set collapses to ×1), or a
// candidate fully suppressed by an overlap/incompatibility with a stronger active
// method (its marginal effect is ×1). Only a strict increase replaces the
// incumbent, so when several candidates tie on the resulting multiplier the first
// in the caller's slice order wins — pass inactive in priority (e.g. catalog
// rank) order for a deterministic, meaningful tiebreak.
func BestAddition(active, inactive []Method, usage MethodUsage, table InteractionTable) (Candidate, bool) {
	current := MultiplierSet(active, usage, table)
	var best Candidate
	found := false
	for _, m := range inactive {
		cand := make([]Method, len(active), len(active)+1)
		copy(cand, active)
		cand = append(cand, m)
		nm := MultiplierSet(cand, usage, table)
		if nm <= current {
			continue // no marginal gain (suppressed, or zero usage)
		}
		if !found || nm > best.NewMultiplier {
			best = Candidate{ID: m.ID, NewMultiplier: nm}
			found = true
		}
	}
	return best, found
}
