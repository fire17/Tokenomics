package economics

import "sort"

// InteractionKind classifies how a flagged method pair adjusts the naive product
// of their multipliers. The zero value ("") behaves as Overlap.
type InteractionKind string

const (
	// Overlap means the two methods target the same waste, so only the stronger
	// multiplier counts (the weaker is suppressed to ×1).
	Overlap InteractionKind = "overlap"
	// Incompatible means the methods cannot both apply; the weaker is suppressed.
	Incompatible InteractionKind = "incompatible"
	// Diminishing means the weaker method still helps but at reduced effect — its
	// excess over 1 is scaled by Factor (e.g. a ×1.5 method with Factor 0.5
	// contributes ×1.25).
	Diminishing InteractionKind = "diminishing"
)

// MethodInteraction is one pairwise rule in the interaction table: an unordered
// pair of method IDs, how they interact, and (for Diminishing) the scale factor.
// This is DATA/config — it may start empty and grow without code changes.
type MethodInteraction struct {
	A      string          `json:"a"`
	B      string          `json:"b"`
	Kind   InteractionKind `json:"kind,omitempty"`
	Factor float64         `json:"factor,omitempty"`
}

// InteractionTable is the pairwise-interaction data consumed by MultiplierSet.
type InteractionTable struct {
	Pairs []MethodInteraction `json:"pairs"`
}

// NewInteractionTable builds a table from entries (a convenience for callers that
// project the recommendation catalog's incompatibilities into interaction rules).
func NewInteractionTable(entries ...MethodInteraction) InteractionTable {
	return InteractionTable{Pairs: entries}
}

// MethodUsage is the usage signal MultiplierSet reads. With zero total tokens
// there is nothing to optimize, so the multiplier is the baseline ×1 no matter
// which methods are active — making usage a genuine input, not a placeholder.
// Richer usage-conditioned weighting plugs in here later without changing the
// signature.
type MethodUsage struct {
	TotalTokens int64
}

// MultiplierSet computes the compounding tokenomics multiplier as a PURE FUNCTION
// of (active methods, usage, interaction table), the VAL-ECON-002 seam:
//
//   - Baseline (no active methods, or zero usage) = ×1 — the reference / lowest.
//   - Independent active methods COMPOUND (their multipliers multiply).
//   - A pair flagged in the table is adjusted per its kind: Overlap/Incompatible
//     suppress the weaker method (only the stronger counts); Diminishing scales
//     the weaker method's excess-over-1 by Factor.
//
// The result is independent of input ordering; duplicate method IDs collapse to
// the last value seen. It can be evaluated for ANY method set — none, the
// currently-detected set, or an arbitrary mock — so side-by-side comparison needs
// no re-architecture.
func MultiplierSet(active []Method, usage MethodUsage, table InteractionTable) float64 {
	if len(active) == 0 || usage.TotalTokens <= 0 {
		return 1.0
	}

	base := make(map[string]float64, len(active))
	for _, m := range active {
		base[m.ID] = m.Multiplier
	}
	effective := make(map[string]float64, len(base))
	for id, v := range base {
		effective[id] = v
	}

	// Deterministic application order regardless of table ordering.
	pairs := make([]MethodInteraction, len(table.Pairs))
	copy(pairs, table.Pairs)
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].A != pairs[j].A {
			return pairs[i].A < pairs[j].A
		}
		if pairs[i].B != pairs[j].B {
			return pairs[i].B < pairs[j].B
		}
		return pairs[i].Kind < pairs[j].Kind
	})

	// A method can be the weaker member of several flagged pairs at once. Apply
	// the STRONGEST suppression per method with a deterministic severity
	// precedence (Incompatible > Overlap > Diminishing) so a Diminishing pair can
	// never undo an Incompatible/Overlap suppression regardless of pair order.
	// Among equally-severe Diminishing pairs the smallest Factor (strongest
	// effect) wins.
	type adjustment struct {
		kind   InteractionKind
		factor float64
		set    bool
	}
	adj := make(map[string]adjustment, len(base))
	for _, p := range pairs {
		ma, oka := base[p.A]
		mb, okb := base[p.B]
		if !oka || !okb {
			continue // only a conflict when both methods are active
		}
		weaker := weakerID(p.A, ma, p.B, mb)
		cur := adj[weaker]
		ps := interactionSeverity(p.Kind)
		switch {
		case !cur.set || ps > interactionSeverity(cur.kind):
			adj[weaker] = adjustment{kind: p.Kind, factor: p.Factor, set: true}
		case ps == interactionSeverity(cur.kind) && p.Kind == Diminishing && p.Factor < cur.factor:
			adj[weaker] = adjustment{kind: p.Kind, factor: p.Factor, set: true}
		}
	}
	for id, a := range adj {
		switch a.kind {
		case Diminishing:
			effective[id] = 1 + (base[id]-1)*a.factor
		default: // Overlap / Incompatible / unset
			effective[id] = 1.0
		}
	}

	ids := make([]string, 0, len(effective))
	for id := range effective {
		ids = append(ids, id)
	}
	sort.Strings(ids) // deterministic product order

	result := 1.0
	for _, id := range ids {
		result *= effective[id]
	}
	return result
}

// interactionSeverity ranks an interaction kind so the strongest suppression
// wins deterministically when a method is flagged in several pairs: Incompatible
// (3) > Overlap (2, also the unset "" default) > Diminishing (1).
func interactionSeverity(k InteractionKind) int {
	switch k {
	case Incompatible:
		return 3
	case Diminishing:
		return 1
	default: // Overlap or unset "" (which MultiplierSet treats as Overlap)
		return 2
	}
}

// weakerID returns the ID of the weaker method in a pair (smaller multiplier);
// ties break on the lexicographically-later ID so the choice is deterministic.
func weakerID(a string, ma float64, b string, mb float64) string {
	switch {
	case ma < mb:
		return a
	case mb < ma:
		return b
	default:
		if a > b {
			return a
		}
		return b
	}
}
