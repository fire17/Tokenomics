package engine

import (
	"tokenomics/internal/core/economics"
	"tokenomics/internal/core/snapshot"
)

// EffectiveMultiplier recomputes the compounding tokenomics multiplier
// (VAL-ECON-002) for an ARBITRARY active recommendation-ID set over the given
// catalog + usage, reusing economics.MultiplierSet — the EXACT seam engine.rating()
// derives snapshot.Rating.TokenomicsMultiplier from the detected active set. This is
// the set-parameterizable helper (recstate #11 R3): a frontend can drive the
// headline × LIVE from a user-adjusted EFFECTIVE ACTIVE SET (e.g. the TUI's SPACE
// toggle that activates/deactivates a rec) without re-running detection.
//
// active[id]==true selects a catalog entry; its EffectiveMult() is the compounding
// factor, and the catalog's pairwise incompatibilities become the interaction table
// (overlap → the weaker method is suppressed), exactly as engine.rating() /
// derivedBottomLine do. Baseline (nothing active, or zero usage) is ×1, so the
// result is honest for any effective set — none, the detected set, or a mock.
func EffectiveMultiplier(catalog []snapshot.CatalogEntry, active map[string]bool, totalTokens int64) float64 {
	var methods []economics.Method
	var table economics.InteractionTable
	for _, e := range catalog {
		for _, other := range e.IncompatibleWith {
			table.Pairs = append(table.Pairs, economics.MethodInteraction{A: e.ID, B: other, Kind: economics.Overlap})
		}
		if active[e.ID] {
			methods = append(methods, economics.Method{ID: e.ID, Multiplier: e.EffectiveMult()})
		}
	}
	return economics.MultiplierSet(methods, economics.MethodUsage{TotalTokens: totalTokens}, table)
}

// EffectiveMonthlySavingsUSD prices the move from a baseline compounding multiplier
// to a (higher) effective one against a measured monthly list-price spend: the same
// monthly work costs monthlyUSD/baseline now and monthlyUSD/effective after, so the
// saving is monthlyUSD × (1 − baseline/effective). It reuses the SAME derivation
// engine.derivedBottomLine uses to price NextBestAction, so the TUI's live effective
// set and the core's bottom line stay on one basis. It is 0 when there is no spend or
// no upside (effective ≤ baseline), never negative.
func EffectiveMonthlySavingsUSD(baseline, effective, monthlyUSD float64) float64 {
	if monthlyUSD <= 0 || effective <= 0 || effective <= baseline {
		return 0
	}
	gain := monthlyUSD * (1 - baseline/effective)
	if gain < 0 {
		return 0
	}
	return gain
}
