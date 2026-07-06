package engine

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"sort"

	"tokenomics/internal/core/snapshot"
)

// FleetSchemaVersion is the fixed discriminator stamped onto every
// FleetDeltaResult so consumers (spine's /preview fleet_delta, the admin SPA)
// can version-gate the payload (RES-3, P20 compat/migration). It intentionally
// matches snapshot.SchemaVersion — the fleet delta rides the same v1 contract.
const FleetSchemaVersion = "1"

// fleetDeltaFormula states the ACTUAL derivation used for FleetDeltaResult.Aggregate,
// shipped verbatim and rendered by every surface (RES-3 claim-honesty, RES-23).
// It is English-only ASCII (server-side localization is the deferred spine
// SEAM-I18N-SERVER, not built here) and describes the exact computation — the
// token-weighted geometric mean — never a rounded or approximate claim. The words
// match the math: TestFleetDeltaFormula recomputes Aggregate from the method this
// string describes and asserts equality.
const fleetDeltaFormula = "Aggregate is the token-weighted geometric mean of each " +
	"device's desired/current effective-multiplier ratio: " +
	"Aggregate = exp(sum over devices of w_i * ln(delta_i)), where delta_i is " +
	"device i's desired-multiplier divided by its current-multiplier and w_i is " +
	"device i's 30-day tokens divided by the total fleet 30-day tokens (the " +
	"weights sum to 1). An empty fleet, zero total tokens, or a non-positive or " +
	"non-finite multiplier contributes the neutral ratio 1.0, so the result is " +
	"always finite and never fabricated."

// DevInput is one device's fleet-delta input: its recommendation Catalog plus the
// current and desired active-method SETS and its trailing 30-day token volume.
// The per-device math is delegated verbatim to engine.EffectiveMultiplier (P12 —
// no re-derivation). The field set is frozen by RES-3 (VAL-ENGINE-001): adding or
// renaming a field is a wire-contract change that fails the shape golden.
//
// DevInput deliberately carries no identity field — the caller's opaque dev_id is
// spine-owned and lives outside this pure core computation. FleetDelta derives a
// stable, content-addressed DevID from each input's identifying content so the
// output can be deterministically ordered and byte-stable regardless of input
// slice order (VAL-ENGINE-008), without this core package taking on identity.
type DevInput struct {
	Catalog        []snapshot.CatalogEntry
	CurrentActive  map[string]bool
	DesiredActive  map[string]bool
	TotalTokens30d int64
}

// DevDelta is one device's computed fleet-delta row: its content-derived DevID,
// the current and desired absolute EffectiveMultiplier values, their desired/current
// Ratio, and the normalized token Weight the aggregate uses. Frozen by RES-3.
type DevDelta struct {
	DevID   string  `json:"dev_id"`
	Current float64 `json:"current"`
	Desired float64 `json:"desired"`
	Ratio   float64 `json:"ratio"`
	Weight  float64 `json:"weight"`
}

// FleetDeltaResult is the transport-ready fleet delta: a fixed SchemaVersion
// discriminator, the per-device rows (sorted by DevID), the token-weighted
// geometric-mean Aggregate RATIO, and the verbatim human-readable Formula. Frozen
// by RES-3; spine renders it as-is and never re-derives (P0/P12).
//
// Aggregate is a dimensionless desired/current RATIO (1.0 == no change), NOT the
// absolute fleet figure summary.aggregate_multiplier (RES-3b) — see
// FleetAbsoluteMultiplier and the distinctness guard test.
type FleetDeltaResult struct {
	SchemaVersion string     `json:"schema_version"`
	PerDev        []DevDelta `json:"per_dev"`
	Aggregate     float64    `json:"aggregate"`
	Formula       string     `json:"formula"`
}

// FleetDelta computes the fleet-wide desired-vs-current multiplier delta across a
// set of devices (RES-3). For each device it delegates the per-device math to
// engine.EffectiveMultiplier (P12): Current = EffectiveMultiplier(Catalog,
// CurrentActive, TotalTokens30d), Desired the same over DesiredActive, and Ratio =
// Desired/Current. The fleet Aggregate is the token-weighted geometric mean of
// those ratios, exp(Σ wᵢ·ln δᵢ), with wᵢ each device's share of total 30-day tokens.
//
// It is a pure function: no I/O, no clock, no map-iteration or input-order
// dependence. PerDev is sorted by the content-derived DevID so identical device
// sets yield byte-identical output regardless of slice order (VAL-ENGINE-008), and
// it is numerically safe on degenerate input — empty devs, zero/negative tokens,
// and non-positive/non-finite multipliers all degrade to defined finite values,
// never NaN/±Inf or a panic (VAL-ENGINE-007, P8/P13).
func FleetDelta(devs []DevInput) FleetDeltaResult {
	res := FleetDeltaResult{
		SchemaVersion: FleetSchemaVersion,
		Aggregate:     1.0, // geometric-mean identity for an empty fleet
		Formula:       fleetDeltaFormula,
	}
	if len(devs) == 0 {
		return res
	}

	// Total 30-day tokens across the fleet (negative volumes clamped to 0 so a
	// bad input can never poison the weight denominator or make a weight negative).
	var total float64
	for _, d := range devs {
		total += clampTokens(d.TotalTokens30d)
	}

	per := make([]DevDelta, 0, len(devs))
	var lnSum float64
	for _, d := range devs {
		// EffectiveMultiplier is a product of positive factors, so it is normally
		// finite and positive; sanitize guards the extreme/degenerate case (overflow
		// to +Inf, or a future ≤0 interaction) to the neutral baseline 1.0 so every
		// stored DevDelta float is finite (VAL-ENGINE-007) — a defined degradation,
		// never a fabricated number (P8/P13).
		current := sanitizeMultiplier(EffectiveMultiplier(d.Catalog, d.CurrentActive, d.TotalTokens30d))
		desired := sanitizeMultiplier(EffectiveMultiplier(d.Catalog, d.DesiredActive, d.TotalTokens30d))
		ratio := safeRatio(current, desired)
		weight := 0.0
		if total > 0 {
			weight = clampTokens(d.TotalTokens30d) / total
		}
		per = append(per, DevDelta{
			DevID:   devID(d),
			Current: current,
			Desired: desired,
			Ratio:   ratio,
			Weight:  weight,
		})
		lnSum += weight * safeLn(ratio)
	}

	// Deterministic, input-order-independent ordering (VAL-ENGINE-008).
	sort.SliceStable(per, func(i, j int) bool { return per[i].DevID < per[j].DevID })

	res.PerDev = per
	res.Aggregate = math.Exp(lnSum) // exp(Σ wᵢ·ln δᵢ)
	return res
}

// FleetAbsoluteMultiplier is the ABSOLUTE current-fleet figure that spine's
// /v1/fleet summary.aggregate_multiplier renders (RES-3b): the token-weighted
// geometric mean of each device's CURRENT absolute EffectiveMultiplier. It is a
// distinct value from FleetDelta's Aggregate (a desired/current RATIO) and the two
// must never be substituted — this shared-core helper is the single authority so
// spine renders it without re-deriving (P0/P12). Degenerate inputs degrade to the
// neutral 1.0 exactly like FleetDelta.
func FleetAbsoluteMultiplier(devs []DevInput) float64 {
	if len(devs) == 0 {
		return 1.0
	}
	var total float64
	for _, d := range devs {
		total += clampTokens(d.TotalTokens30d)
	}
	if total <= 0 {
		return 1.0
	}
	var lnSum float64
	for _, d := range devs {
		current := EffectiveMultiplier(d.Catalog, d.CurrentActive, d.TotalTokens30d)
		w := clampTokens(d.TotalTokens30d) / total
		lnSum += w * safeLn(current)
	}
	return math.Exp(lnSum)
}

// safeRatio returns desired/current guarded so ln/division downstream can never
// produce NaN/±Inf: a non-positive or non-finite current or desired degrades to
// the neutral ratio 1.0 (a defined finite value, never a fabricated number —
// P8/P13). EffectiveMultiplier cannot emit ≤0 today (it is a product of positive
// factors), but this is defense-in-depth for future interaction kinds (e.g.
// Diminishing) and for overflow to +Inf on extreme multipliers.
func safeRatio(current, desired float64) float64 {
	if !finitePositive(current) || !finitePositive(desired) {
		return 1.0
	}
	r := desired / current
	if !finitePositive(r) {
		return 1.0
	}
	return r
}

// sanitizeMultiplier returns x when it is a finite positive multiplier, else the
// neutral baseline 1.0 — so a degenerate/overflowed EffectiveMultiplier never
// stores a NaN/±Inf/≤0 value into a DevDelta (VAL-ENGINE-007).
func sanitizeMultiplier(x float64) float64 {
	if finitePositive(x) {
		return x
	}
	return 1.0
}

// safeLn is ln(x) for a finite positive x, and 0 (the geometric-mean neutral)
// otherwise, so a guarded/degenerate ratio contributes nothing to the aggregate.
func safeLn(x float64) float64 {
	if !finitePositive(x) {
		return 0
	}
	return math.Log(x)
}

// finitePositive reports whether x is a finite, strictly-positive number.
func finitePositive(x float64) bool {
	return x > 0 && !math.IsInf(x, 0) && !math.IsNaN(x)
}

// clampTokens floors a token count at 0 so a negative volume contributes no weight.
func clampTokens(n int64) float64 {
	if n < 0 {
		return 0
	}
	return float64(n)
}

// devID derives a stable, content-addressed identifier for a device from the
// inputs that determine its delta (30-day tokens, catalog IDs + effective
// multipliers + incompatibilities, and the current/desired active sets). It is
// order-independent (sets and slices are canonicalized before hashing) so shuffled
// input yields identical IDs, and collision-safe enough for fleet sizes: two
// devices share an ID only when their inputs — and therefore their DevDelta rows —
// are identical, in which case order between them is immaterial to the output bytes.
func devID(d DevInput) string {
	h := sha256.New()

	var num [10]byte
	n := binary.PutVarint(num[:], d.TotalTokens30d)
	h.Write(num[:n])
	h.Write([]byte{'|'})

	cat := make([]snapshot.CatalogEntry, len(d.Catalog))
	copy(cat, d.Catalog)
	sort.Slice(cat, func(i, j int) bool { return cat[i].ID < cat[j].ID })
	for _, e := range cat {
		// hash.Hash.Write / io.WriteString to it never return an error.
		_, _ = io.WriteString(h, e.ID)
		h.Write([]byte{0})
		var fb [8]byte
		binary.BigEndian.PutUint64(fb[:], math.Float64bits(e.EffectiveMult()))
		h.Write(fb[:])
		inc := append([]string(nil), e.IncompatibleWith...)
		sort.Strings(inc)
		for _, x := range inc {
			_, _ = io.WriteString(h, x)
			h.Write([]byte{0})
		}
		h.Write([]byte{'\n'})
	}
	h.Write([]byte{'|'})
	writeActive(h, d.CurrentActive)
	h.Write([]byte{'|'})
	writeActive(h, d.DesiredActive)

	sum := h.Sum(nil)
	return hex.EncodeToString(sum[:8])
}

// writeActive hashes the true-valued keys of an active-method set in sorted order,
// so map iteration order never affects the fingerprint.
func writeActive(h io.Writer, m map[string]bool) {
	keys := make([]string, 0, len(m))
	for k, v := range m {
		if v {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		// h is always a hash.Hash here; its Write never returns an error.
		_, _ = io.WriteString(h, k)
		_, _ = h.Write([]byte{0})
	}
}
