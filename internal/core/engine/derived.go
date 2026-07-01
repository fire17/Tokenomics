package engine

import (
	"tokenomics/internal/core/economics"
	"tokenomics/internal/core/snapshot"
)

// derivedBottomLine computes the two DERIVED bottom-line economics metrics the
// frontend's 3-mode bottom line renders: NEXT-BEST-ACTION and WASTED-PCT.
//
// Both operate over the FULL recommendation catalog — every category, not only
// the method-category entries the rating multiplier uses — because a next-best
// action can be any recommendation (a skill or super-tool, not just a "method").
// Each entry's Present flag is the "active" signal and EffectiveMult() its
// compounding multiplier, projected through the SAME interaction seam
// (VAL-ECON-002) the rating uses. This makes the current multiplier here a
// superset of snapshot.Rating.TokenomicsMultiplier (which counts method-category
// entries only).
//
//   - current   = compounding multiplier of the ACTIVE (Present) recommendations.
//   - achievable = compounding multiplier if EVERY recommendation were active.
//   - WASTED-PCT = clamp(0..100, (1 − current ÷ achievable) × 100): how far
//     current economics sit below the achievable ceiling.
//   - NEXT-BEST  = the not-yet-active recommendation whose activation gives the
//     largest projected multiplier, priced into a monthly-$ gain via monthlyUSD.
//
// monthlyUSD is the measured 30-day list-price spend (the anchor that turns a
// multiplier delta into dollars); totalTokens is the all-time token count that
// gates the multiplier (zero usage → baseline ×1 everywhere → honest zero
// metrics). Nothing here is hardcoded; every number is derived from the live
// catalog and measured usage.
func derivedBottomLine(catalog []snapshot.CatalogEntry, monthlyUSD float64, totalTokens int64) (snapshot.NextBestAction, float64) {
	table := catalogInteractionTable(catalog)
	usage := economics.MethodUsage{TotalTokens: totalTokens}

	var active, all, inactive []economics.Method
	names := make(map[string]string, len(catalog))
	for _, e := range catalog {
		m := economics.Method{ID: e.ID, Multiplier: e.EffectiveMult()}
		all = append(all, m)
		names[e.ID] = e.Title
		if e.Present {
			active = append(active, m)
		} else {
			inactive = append(inactive, m)
		}
	}

	current := economics.MultiplierSet(active, usage, table)
	achievable := economics.AchievableMultiplier(all, usage, table)

	wasted := 0.0
	if achievable > 0 {
		wasted = (1 - current/achievable) * 100
	}
	wasted = clampPct(wasted)

	var nba snapshot.NextBestAction
	if cand, ok := economics.BestAddition(active, inactive, usage, table); ok {
		// Monthly-$ gain from raising the current multiplier to the projected one:
		// the same monthly work costs monthlyUSD/current now and monthlyUSD/new
		// after activation, so the saving is monthlyUSD × (1 − current/new). It is
		// 0 when there is no measured monthly spend (the multiplier still rises, but
		// the gain cannot be priced) and is bounded above by monthlyUSD.
		gain := 0.0
		if cand.NewMultiplier > 0 {
			gain = monthlyUSD * (1 - current/cand.NewMultiplier)
		}
		if gain < 0 {
			gain = 0
		}
		nba = snapshot.NextBestAction{
			RecKey:                  cand.ID,
			RecName:                 names[cand.ID],
			ProjectedMultiplier:     cand.NewMultiplier,
			ProjectedMonthlyUSDGain: gain,
		}
	}
	return nba, wasted
}

// catalogInteractionTable projects the catalog's pairwise incompatibilities into
// the economics interaction table (as Overlap rules), so the derived metrics
// score any on/off recommendation set through the same compounding seam the
// engine's rating uses. It is catalog data, so it stays user-editable with no
// logic change.
func catalogInteractionTable(catalog []snapshot.CatalogEntry) economics.InteractionTable {
	var table economics.InteractionTable
	for _, e := range catalog {
		for _, other := range e.IncompatibleWith {
			table.Pairs = append(table.Pairs, economics.MethodInteraction{A: e.ID, B: other, Kind: economics.Overlap})
		}
	}
	return table
}

// clampPct clamps a percentage into the 0..100 range.
func clampPct(v float64) float64 {
	switch {
	case v < 0:
		return 0
	case v > 100:
		return 100
	default:
		return v
	}
}
