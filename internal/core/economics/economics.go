// Package economics holds the pure scoring seams: the compounding tokenomics
// multiplier (a function of the ACTIVE-METHOD SET, VAL-ECON-002) and the
// rating-grade mapping. Keeping scoring a pure function of an explicit method
// set — not a single hardcoded "current" score — makes side-by-side and mock
// views (0-optimization / current / arbitrary mock) trivial to add later.
//
// This is a core engine package (VAL-ARCH-001): standard library only, never a
// presentation/TUI package.
package economics

import "sort"

// Method is one active optimization method and its multiplier. By convention a
// method that "saves 50% of tokens" has Multiplier 2.0 (2× the work for the
// same cost). The baseline (no methods) is 1.0.
type Method struct {
	ID         string
	Multiplier float64
}

// Interaction is an unordered pair of method IDs whose multipliers do NOT
// compound (overlap / diminishing returns / incompatibility). When both are
// active, only the stronger multiplier counts.
type Interaction struct {
	A string
	B string
}

// Multiplier computes the compounding tokenomics multiplier for a SET of
// active methods. It is a pure function: baseline 1.0, methods multiply
// (compound), except that for every non-compounding pair where both methods
// are active the weaker (smaller multiplier) is suppressed so it does not
// additionally compound. Order of inputs does not affect the result;
// duplicate IDs collapse to the last value seen.
func Multiplier(active []Method, nonCompounding []Interaction) float64 {
	byID := make(map[string]float64, len(active))
	for _, m := range active {
		byID[m.ID] = m.Multiplier
	}

	suppressed := make(map[string]bool)
	for _, pair := range nonCompounding {
		ma, oka := byID[pair.A]
		mb, okb := byID[pair.B]
		if !oka || !okb {
			continue // not a conflict unless both are active
		}
		// Suppress the weaker; ties suppress the lexicographically-later ID so
		// the result is deterministic regardless of input order.
		switch {
		case ma > mb:
			suppressed[pair.B] = true
		case mb > ma:
			suppressed[pair.A] = true
		default:
			if pair.A < pair.B {
				suppressed[pair.B] = true
			} else {
				suppressed[pair.A] = true
			}
		}
	}

	ids := make([]string, 0, len(byID))
	for id := range byID {
		ids = append(ids, id)
	}
	sort.Strings(ids) // deterministic product order (also stable for floats)

	result := 1.0
	for _, id := range ids {
		if suppressed[id] {
			continue
		}
		result *= byID[id]
	}
	return result
}

// DefaultThresholds is the A–F cutoff table used when config supplies none.
var DefaultThresholds = map[string]float64{"A": 90, "B": 80, "C": 70, "D": 60}

// Grade maps a 0–100 score to a letter using the supplied thresholds (A/B/C/D
// floors; anything below D is F). A nil/empty map falls back to
// DefaultThresholds.
func Grade(score float64, thresholds map[string]float64) string {
	t := thresholds
	if len(t) == 0 {
		t = DefaultThresholds
	}
	switch {
	case score >= t["A"]:
		return "A"
	case score >= t["B"]:
		return "B"
	case score >= t["C"]:
		return "C"
	case score >= t["D"]:
		return "D"
	default:
		return "F"
	}
}
