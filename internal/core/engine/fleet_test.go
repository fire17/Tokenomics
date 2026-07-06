package engine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/core/testutil/goldentest"
)

// fleetTestCatalog is a shared catalog of independent (non-conflicting) methods
// used by the fleet-delta fixtures so per-dev EffectiveMultiplier values are easy
// to hand-compute: {} => x1, {a} => x2, {c} => x4, {a,b} => x3, {big} => x8.
func fleetTestCatalog() []snapshot.CatalogEntry {
	return []snapshot.CatalogEntry{
		{ID: "a", EffectiveMultiplier: 2.0},
		{ID: "b", EffectiveMultiplier: 1.5},
		{ID: "c", EffectiveMultiplier: 4.0},
		{ID: "big", EffectiveMultiplier: 8.0},
	}
}

const fleetUsage = 1_000_000

// writeOrCompareGolden routes every engine golden through the single repo helper
// (VAL-GOLDEN-001). These goldens predate the testdata/golden layout, so they are
// compared in place via AssertFile at testdata/<name>.
func writeOrCompareGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	goldentest.AssertFile(t, got, filepath.Join("testdata", name))
}

// typeFieldDump renders a struct type's field names + reflect kinds + declared
// type strings, one per line — the frozen RES-3 shape.
func typeFieldDump(v any) string {
	rt := reflect.TypeOf(v)
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\n", rt.Name())
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		fmt.Fprintf(&b, "  %s %s (%s)\n", f.Name, f.Type.String(), f.Type.Kind())
	}
	return b.String()
}

// VAL-ENGINE-001: the FleetDelta API surface exists with the RES-3-exact types.
// A reflect-based field enumeration is pinned to a checked-in golden matching
// RECONCILIATION.md RES-3 verbatim; any renamed/missing/extra field drifts it.
func TestFleetDeltaShape(t *testing.T) {
	// FleetDelta must exist with the exact signature (compile-time proof).
	// Assign through a typed parameter so the exact signature is proven at
	// compile time (a plain var initializer would let the type be inferred).
	assertFleetDeltaSig(FleetDelta)

	dump := typeFieldDump(DevInput{}) + typeFieldDump(DevDelta{}) + typeFieldDump(FleetDeltaResult{})
	writeOrCompareGolden(t, "fleet_types.golden", []byte(dump))
}

// assertFleetDeltaSig pins FleetDelta's exact signature at compile time: only a
// func([]DevInput) FleetDeltaResult is assignable to its parameter.
func assertFleetDeltaSig(func([]DevInput) FleetDeltaResult) {}

// VAL-ENGINE-002: exactly one DevDelta per DevInput, per-dev math delegated
// verbatim to engine.EffectiveMultiplier, Ratio == Desired/Current.
func TestFleetDeltaPerDev(t *testing.T) {
	cat := fleetTestCatalog()
	devs := []DevInput{
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"a": true}, TotalTokens30d: fleetUsage},
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"c": true}, TotalTokens30d: 3 * fleetUsage},
		{Catalog: cat, CurrentActive: map[string]bool{"a": true}, DesiredActive: map[string]bool{"a": true, "b": true}, TotalTokens30d: fleetUsage},
	}
	res := FleetDelta(devs)

	if len(res.PerDev) != len(devs) {
		t.Fatalf("len(PerDev)=%d, want %d (one per DevInput)", len(res.PerDev), len(devs))
	}

	// Map each returned row back to its input by the content-derived DevID.
	byID := map[string]DevInput{}
	for _, d := range devs {
		byID[devID(d)] = d
	}
	for _, dd := range res.PerDev {
		in, ok := byID[dd.DevID]
		if !ok {
			t.Fatalf("DevDelta %q does not correspond to any input", dd.DevID)
		}
		// Independent direct calls — the per-dev values must be delegated verbatim.
		wantCur := EffectiveMultiplier(in.Catalog, in.CurrentActive, in.TotalTokens30d)
		wantDes := EffectiveMultiplier(in.Catalog, in.DesiredActive, in.TotalTokens30d)
		if !approx(dd.Current, wantCur) {
			t.Errorf("dev %s Current=%v, want EffectiveMultiplier=%v", dd.DevID, dd.Current, wantCur)
		}
		if !approx(dd.Desired, wantDes) {
			t.Errorf("dev %s Desired=%v, want EffectiveMultiplier=%v", dd.DevID, dd.Desired, wantDes)
		}
		if !approx(dd.Ratio, wantDes/wantCur) {
			t.Errorf("dev %s Ratio=%v, want Desired/Current=%v", dd.DevID, dd.Ratio, wantDes/wantCur)
		}
	}
}

// VAL-ENGINE-003: Aggregate is the token-weighted geometric mean of the per-dev
// ratios, weights sum to 1, and a heavier dev shifts the aggregate more.
func TestFleetDeltaAggregate(t *testing.T) {
	cat := fleetTestCatalog()
	devs := []DevInput{
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"a": true}, TotalTokens30d: fleetUsage},                     // δ=2, tok=1e6
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"c": true}, TotalTokens30d: 3 * fleetUsage},                 // δ=4, tok=3e6
		{Catalog: cat, CurrentActive: map[string]bool{"a": true}, DesiredActive: map[string]bool{"a": true, "b": true}, TotalTokens30d: fleetUsage}, // δ=1.5, tok=1e6
	}
	res := FleetDelta(devs)

	// Hand-computed oracle: weights 0.2 / 0.6 / 0.2 over ratios 2 / 4 / 1.5.
	const w1, w2, w3 = 0.2, 0.6, 0.2
	oracle := math.Exp(w1*math.Log(2.0) + w2*math.Log(4.0) + w3*math.Log(1.5))
	if !approx(res.Aggregate, oracle) {
		t.Errorf("Aggregate=%v, want hand-computed exp(Σ w·ln δ)=%v", res.Aggregate, oracle)
	}

	var sumW float64
	for _, dd := range res.PerDev {
		sumW += dd.Weight
	}
	if !approx(sumW, 1.0) {
		t.Errorf("Σ Weight=%v, want 1.0", sumW)
	}

	// A higher-token dev shifts the aggregate more than an equal-ratio low-token
	// dev: put all the extra ratio on the heavy dev vs the light dev and compare.
	base := []DevInput{
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{}, TotalTokens30d: fleetUsage},     // δ=1 (light)
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{}, TotalTokens30d: 9 * fleetUsage}, // δ=1 (heavy)
	}
	heavyChanges := []DevInput{
		base[0],
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"a": true}, TotalTokens30d: 9 * fleetUsage}, // heavy dev δ=2
	}
	lightChanges := []DevInput{
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"a": true}, TotalTokens30d: fleetUsage}, // light dev δ=2
		base[1],
	}
	heavyAgg := FleetDelta(heavyChanges).Aggregate
	lightAgg := FleetDelta(lightChanges).Aggregate
	if !(heavyAgg > lightAgg) {
		t.Errorf("heavy-token change agg=%v should exceed light-token change agg=%v", heavyAgg, lightAgg)
	}
}

// VAL-ENGINE-004: Aggregate is a desired/current RATIO (==1.0 on no change) and is
// distinct-by-construction from the ABSOLUTE fleet figure (RES-3b): the two must
// never be substituted.
func TestFleetDeltaRatioIdentity(t *testing.T) {
	cat := fleetTestCatalog()
	// Every dev's desired == current ⇒ ratio 1 for all ⇒ Aggregate == 1.0.
	noChange := []DevInput{
		{Catalog: cat, CurrentActive: map[string]bool{"a": true}, DesiredActive: map[string]bool{"a": true}, TotalTokens30d: fleetUsage},
		{Catalog: cat, CurrentActive: map[string]bool{"big": true}, DesiredActive: map[string]bool{"big": true}, TotalTokens30d: fleetUsage},
	}
	res := FleetDelta(noChange)
	if !approx(res.Aggregate, 1.0) {
		t.Errorf("Aggregate=%v, want 1.0 when desired==current for all devs", res.Aggregate)
	}

	// RES-3b: on a fleet whose absolute multipliers are ×2 / ×8, the FleetDelta
	// Aggregate (a ratio) and the absolute token-weighted geo-mean differ.
	absolute := FleetAbsoluteMultiplier(noChange)
	wantAbs := math.Exp(0.5*math.Log(2.0) + 0.5*math.Log(8.0)) // = 4.0
	if !approx(absolute, wantAbs) {
		t.Errorf("FleetAbsoluteMultiplier=%v, want %v (token-weighted geo-mean of per-dev EffectiveMultiplier)", absolute, wantAbs)
	}
	if approx(res.Aggregate, absolute) {
		t.Fatalf("RES-3b violated: ratio Aggregate (%v) must never equal absolute figure (%v)", res.Aggregate, absolute)
	}
}

// VAL-ENGINE-005: every result carries the fixed "1" SchemaVersion discriminator,
// on both non-empty and empty input, and it marshals to "schema_version":"1".
func TestFleetDeltaSchemaVersion(t *testing.T) {
	cat := fleetTestCatalog()
	nonEmpty := FleetDelta([]DevInput{{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"a": true}, TotalTokens30d: fleetUsage}})
	empty := FleetDelta(nil)
	if nonEmpty.SchemaVersion != "1" {
		t.Errorf("non-empty SchemaVersion=%q, want \"1\"", nonEmpty.SchemaVersion)
	}
	if empty.SchemaVersion != "1" {
		t.Errorf("empty SchemaVersion=%q, want \"1\"", empty.SchemaVersion)
	}
	b, err := json.Marshal(nonEmpty)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b, []byte(`"schema_version":"1"`)) {
		t.Errorf("marshalled JSON missing \"schema_version\":\"1\": %s", b)
	}
}

// VAL-ENGINE-006: Formula is deterministic, non-empty English-only ASCII, pinned
// to a golden, and the words match the math (recompute Aggregate from the method
// the Formula describes).
func TestFleetDeltaFormula(t *testing.T) {
	cat := fleetTestCatalog()
	devs := []DevInput{
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"a": true}, TotalTokens30d: fleetUsage},
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"c": true}, TotalTokens30d: 3 * fleetUsage},
	}
	a := FleetDelta(devs).Formula
	b := FleetDelta(devs).Formula
	if a != b {
		t.Fatalf("Formula not deterministic:\n a=%q\n b=%q", a, b)
	}
	if a == "" {
		t.Fatal("Formula is empty")
	}
	for i := 0; i < len(a); i++ {
		if a[i] < 0x20 || a[i] > 0x7e {
			t.Fatalf("Formula contains non-ASCII/control byte 0x%02x at %d (English-only, RES-23)", a[i], i)
		}
	}
	writeOrCompareGolden(t, "fleet_formula.golden", []byte(a))

	// The words match the math: recompute exp(Σ w·ln δ) from the returned PerDev.
	res := FleetDelta(devs)
	var lnSum float64
	for _, dd := range res.PerDev {
		lnSum += dd.Weight * math.Log(dd.Ratio)
	}
	if !approx(math.Exp(lnSum), res.Aggregate) {
		t.Errorf("Formula/math mismatch: recomputed exp(Σ w·ln δ)=%v vs Aggregate=%v", math.Exp(lnSum), res.Aggregate)
	}
}

// VAL-ENGINE-007: numerically safe on degenerate input — no panic, no NaN/Inf,
// empty ⇒ Aggregate 1.0, zero-token dev ⇒ Weight 0, non-positive/non-finite
// multipliers guarded.
func TestFleetDeltaDegenerate(t *testing.T) {
	cat := fleetTestCatalog()

	// (1) empty input.
	empty := FleetDelta(nil)
	if !approx(empty.Aggregate, 1.0) {
		t.Errorf("empty Aggregate=%v, want 1.0", empty.Aggregate)
	}
	if len(empty.PerDev) != 0 {
		t.Errorf("empty PerDev len=%d, want 0", len(empty.PerDev))
	}

	// (2) all-zero-token: total tokens 0 ⇒ weights 0, aggregate identity 1.0.
	zero := FleetDelta([]DevInput{
		{Catalog: cat, CurrentActive: map[string]bool{"a": true}, DesiredActive: map[string]bool{"a": true, "b": true}, TotalTokens30d: 0},
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"c": true}, TotalTokens30d: 0},
	})
	for _, dd := range zero.PerDev {
		if dd.Weight != 0 {
			t.Errorf("zero-token dev Weight=%v, want 0", dd.Weight)
		}
	}
	if !approx(zero.Aggregate, 1.0) {
		t.Errorf("all-zero-token Aggregate=%v, want 1.0", zero.Aggregate)
	}

	// (3) single dev with usage: Aggregate == that dev's ratio (weight 1).
	single := FleetDelta([]DevInput{
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"c": true}, TotalTokens30d: fleetUsage},
	})
	if len(single.PerDev) != 1 || !approx(single.PerDev[0].Weight, 1.0) {
		t.Fatalf("single dev: PerDev=%+v, want one row weight 1.0", single.PerDev)
	}
	if !approx(single.Aggregate, single.PerDev[0].Ratio) {
		t.Errorf("single-dev Aggregate=%v, want its ratio %v", single.Aggregate, single.PerDev[0].Ratio)
	}

	// (4) overflow to +Inf multiplier via extreme catalog values — the guard must
	// keep every output finite.
	huge := []snapshot.CatalogEntry{{ID: "x", EffectiveMultiplier: 1e308}, {ID: "y", EffectiveMultiplier: 1e308}}
	inf := FleetDelta([]DevInput{
		{Catalog: huge, CurrentActive: map[string]bool{"x": true, "y": true}, DesiredActive: map[string]bool{"x": true}, TotalTokens30d: fleetUsage},
	})
	assertAllFinite(t, "overflow", inf)

	// Assert every float in the returned rows/aggregate is finite for all cases.
	for _, r := range []FleetDeltaResult{empty, zero, single, inf} {
		assertAllFinite(t, "degenerate", r)
	}

	// (5) non-positive / non-finite multiplier guard, tested at the ratio helper
	// (EffectiveMultiplier cannot emit ≤0 today; the guard is defense-in-depth).
	for _, tc := range []struct{ cur, des float64 }{
		{0, 2},
		{2, 0},
		{-1, 2},
		{2, -1},
		{math.Inf(1), 2},
		{2, math.Inf(1)},
		{math.NaN(), 2},
		{2, math.NaN()},
		{0, 0},
	} {
		got := safeRatio(tc.cur, tc.des)
		if math.IsNaN(got) || math.IsInf(got, 0) || got <= 0 {
			t.Errorf("safeRatio(%v,%v)=%v, want a defined finite positive value", tc.cur, tc.des, got)
		}
	}
	if math.Log(1) != 0 || safeLn(0) != 0 || safeLn(-1) != 0 || safeLn(math.Inf(1)) != 0 {
		t.Error("safeLn must return 0 for non-positive/non-finite input")
	}
}

func assertAllFinite(t *testing.T, label string, r FleetDeltaResult) {
	t.Helper()
	if math.IsNaN(r.Aggregate) || math.IsInf(r.Aggregate, 0) {
		t.Errorf("%s: Aggregate=%v not finite", label, r.Aggregate)
	}
	for _, dd := range r.PerDev {
		for name, v := range map[string]float64{"Current": dd.Current, "Desired": dd.Desired, "Ratio": dd.Ratio, "Weight": dd.Weight} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Errorf("%s: dev %s %s=%v not finite", label, dd.DevID, name, v)
			}
		}
	}
}

// VAL-ENGINE-008: FleetDelta is pure and stably ordered — identical devs (even
// shuffled) yield byte-identical JSON, and PerDev is sorted ascending by DevID.
func TestFleetDeltaDeterministic(t *testing.T) {
	cat := fleetTestCatalog()
	devs := []DevInput{
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"a": true}, TotalTokens30d: fleetUsage},
		{Catalog: cat, CurrentActive: map[string]bool{}, DesiredActive: map[string]bool{"c": true}, TotalTokens30d: 3 * fleetUsage},
		{Catalog: cat, CurrentActive: map[string]bool{"a": true}, DesiredActive: map[string]bool{"a": true, "b": true}, TotalTokens30d: 2 * fleetUsage},
		{Catalog: cat, CurrentActive: map[string]bool{"big": true}, DesiredActive: map[string]bool{"big": true, "b": true}, TotalTokens30d: 5 * fleetUsage},
	}
	shuffled := []DevInput{devs[2], devs[0], devs[3], devs[1]}

	j1 := mustJSON(t, FleetDelta(devs))
	j2 := mustJSON(t, FleetDelta(devs))
	j3 := mustJSON(t, FleetDelta(shuffled))
	if !bytes.Equal(j1, j2) {
		t.Error("FleetDelta not deterministic across identical calls")
	}
	if !bytes.Equal(j1, j3) {
		t.Errorf("FleetDelta output changed under input shuffle:\n orig=%s\n shuf=%s", j1, j3)
	}

	res := FleetDelta(devs)
	ids := make([]string, len(res.PerDev))
	for i, dd := range res.PerDev {
		ids[i] = dd.DevID
	}
	if !sort.StringsAreSorted(ids) {
		t.Errorf("PerDev not sorted ascending by DevID: %v", ids)
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
