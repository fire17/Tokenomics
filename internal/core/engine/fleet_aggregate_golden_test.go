package engine

import (
	"fmt"
	"math"
	"testing"

	"tokenomics/internal/core/testutil/goldentest"
)

// TestFleetAggregateDistinctGolden (VAL-GOLDEN-012, RES-3b) freezes BOTH
// server-computed fleet figures over ONE fixture fleet and proves they are
// distinct by construction:
//   - summary.aggregate_multiplier — the ABSOLUTE token-weighted geometric mean
//     of per-dev engine.EffectiveMultiplier (FleetAbsoluteMultiplier).
//   - engine.FleetDeltaResult.Aggregate — the desired/current RATIO
//     exp(Σ wᵢ·ln δᵢ) (FleetDelta).
//
// Swapping one for the other (a real, tempting bug) turns this red.
func TestFleetAggregateDistinctGolden(t *testing.T) {
	cat := fleetTestCatalog() // {a:2, b:1.5, c:4, big:8}
	devs := []DevInput{
		// current={} desired={a}: δ = 2/1 = 2; absolute (current) = 1
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"a": true}, TotalTokens30d: fleetUsage},
		// current={a} desired={a,c}: δ = 8/2 = 4; absolute (current) = 2
		{Catalog: cat, CurrentActive: map[string]bool{"a": true}, DesiredActive: map[string]bool{"a": true, "c": true}, TotalTokens30d: 3 * fleetUsage},
		// current={c} desired={c}: δ = 4/4 = 1; absolute (current) = 4
		{Catalog: cat, CurrentActive: map[string]bool{"c": true}, DesiredActive: map[string]bool{"c": true}, TotalTokens30d: fleetUsage},
	}

	absolute := FleetAbsoluteMultiplier(devs)
	ratio := FleetDelta(devs).Aggregate

	// The two are distinct server values — never substitutable for one another.
	if math.Abs(absolute-ratio) < 1e-9 {
		t.Fatalf("absolute (%v) and ratio (%v) coincide — the fixture must keep them distinct", absolute, ratio)
	}

	out := fmt.Sprintf(
		"# RES-3b: two DISTINCT server-computed fleet figures over one fixture fleet.\n"+
			"# aggregate_multiplier = ABSOLUTE token-weighted geo-mean of per-dev EffectiveMultiplier.\n"+
			"# fleet_delta.aggregate = desired/current RATIO exp(sum w_i * ln delta_i).\n"+
			"# Swapping one for the other turns this golden red.\n"+
			"aggregate_multiplier (absolute) = %.6f\n"+
			"fleet_delta.aggregate (ratio)   = %.6f\n",
		absolute, ratio,
	)

	goldentest.Assert(t, []byte(out), "fleet_aggregate_distinct.golden")
}
