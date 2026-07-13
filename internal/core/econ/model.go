// Package econ is the AUTHORITATIVE sectioned economic model — the master
// equation that turns recommendations into savings, multipliers, and
// effective-efficiency numbers. It is the Go source of truth that the client-side
// mirror web/src/econ/model.ts reproduces byte-for-byte (latency is emotion: the
// what-if simulator re-flows in <16ms without a server round-trip). Both sides
// MUST produce identical numbers for identical inputs — econ_diff_test.go pins
// that against values emitted by the TS oracle.
//
// It is a stdlib-only LEAF (mirrors internal/core/snapshot): it imports nothing
// from the rest of core, so nothing about the frozen snapshot contract changes by
// adding it (VAL-ARCH-001, SchemaVersion "1" untouched).
//
// The one primitive everything derives from is the REMAINING FRACTION r = new/base
// ∈ (0,1] (values >1 are allowed for methods that deliberately spend MORE to buy
// quality). r is chosen over percent or multiplier because r is what COMPOUNDS by
// multiplication — percentages don't add, multipliers are unbounded, r just works.
//
// Temporal / horizon value (auto-compaction's per-turn accumulation, codex's
// "double the task horizon") is carried as a quality band q≥1 and/or a consumption
// reduction spread across the sections it actually touches — NOT forced into a
// single consumption bar. That is the oracle's resolution; a distinct horizon
// plane can be layered on later if it ever needs to read out separately from q,
// but the reference model folds it into q, so this mirror does too (no divergence).
package econ

// ---- the primitive + conversions ---------------------------------------------

// PctFromR is savings percent p (0..1) from a remaining fraction r: p = 1 − r.
func PctFromR(r float64) float64 { return 1 - r }

// MultFromR is the efficiency multiplier m (budget stretches m×) from r: m = 1/r.
func MultFromR(r float64) float64 { return 1 / r }

// RFromPct is r from a savings percent p (0..1): 50% → 0.5.
func RFromPct(p float64) float64 { return 1 - p }

// RFromMult is r from an efficiency multiplier m: ×2 → 0.5, ×40 → 0.025.
func RFromMult(m float64) float64 { return 1 / m }

// MultFromPct is the multiplier a savings percent implies DIRECTLY: 50% → ×2 (NOT
// ×1.5), 90% → ×10. This is INV-calc gap 5: the missing conversion that lets a
// recommendation STATE a percentage and have it become a compounding multiplier
// (the Go engine previously only went multiplier → percent, one way).
func MultFromPct(p float64) float64 { return 1 / (1 - p) }

// PctFromMult is the percent a multiplier implies directly: ×40 → 0.975 (97.5%).
func PctFromMult(m float64) float64 { return 1 - 1/m }

// ---- ranges: every claim is optimistic / realistic / proven-minimal ----------

// Provenance is how well-grounded a method's numbers are. Nothing is "measured"
// until the per-user benchmarking pipeline runs — the 20 seeds are all estimates.
type Provenance string

const (
	// ProvMeasured is a per-user measured figure (none yet — reserved).
	ProvMeasured Provenance = "measured"
	// ProvAssumed is our own model figure (whole-session estimate).
	ProvAssumed Provenance = "assumed"
	// ProvVendorClaimed leans on a vendor headline benchmark.
	ProvVendorClaimed Provenance = "vendor-claimed"
)

// Plane distinguishes token reduction from price ($/token) reduction from quality
// (value-per-token) lift. It is descriptive metadata: Evaluate treats every
// bySection band uniformly regardless of plane, and reads quality separately.
type Plane string

// The three planes: token reduction, $/token reduction, and yield lift.
const (
	PlaneConsumption Plane = "consumption"
	PlanePrice       Plane = "price"
	PlaneQuality     Plane = "quality"
)

// Band is an interval of remaining-fractions; Proven is the most conservative
// (largest r / least savings), Optimistic the most aggressive (smallest r). A
// QUALITY band stores the yield multiplier q≥1 DIRECTLY (not a remaining fraction)
// — the one place a Band's numbers mean "multiplier" not "remaining".
type Band struct {
	Optimistic float64 `json:"optimistic"` // smallest r
	Realistic  float64 `json:"realistic"`
	Proven     float64 `json:"proven"` // largest r (measured floor)
}

// BandFromPct builds a Band from a savings-percent range: BandFromPct(0.6,0.8,0.9)
// → proven claim 60% (r .4), optimistic 90% (r .1).
func BandFromPct(proven, realistic, optimistic float64) Band {
	return Band{Proven: RFromPct(proven), Realistic: RFromPct(realistic), Optimistic: RFromPct(optimistic)}
}

// BandFromMult builds a Band from a multiplier range: BandFromMult(2,4,10).
func BandFromMult(proven, realistic, optimistic float64) Band {
	return Band{Proven: RFromMult(proven), Realistic: RFromMult(realistic), Optimistic: RFromMult(optimistic)}
}

// IdentityBand is a method that doesn't touch a section: r = 1 in every band.
func IdentityBand() Band { return Band{Optimistic: 1, Realistic: 1, Proven: 1} }

// QualityBand stores a yield multiplier q≥1 directly: QualityBand(1.2,1.5,2.0).
func QualityBand(proven, realistic, optimistic float64) Band {
	return Band{Optimistic: optimistic, Realistic: realistic, Proven: proven}
}

// ComposeBands multiplies two bands band-wise (compounding within a section).
func ComposeBands(a, b Band) Band {
	return Band{
		Optimistic: a.Optimistic * b.Optimistic,
		Realistic:  a.Realistic * b.Realistic,
		Proven:     a.Proven * b.Proven,
	}
}

// Claim selects which of the three levels to read out.
type Claim string

// The three claim levels, most to least aggressive.
const (
	ClaimOptimistic Claim = "optimistic"
	ClaimRealistic  Claim = "realistic"
	ClaimProven     Claim = "proven"
)

func bandVal(b Band, claim Claim) float64 {
	switch claim {
	case ClaimOptimistic:
		return b.Optimistic
	case ClaimProven:
		return b.Proven
	default: // realistic (also the zero-value default)
		return b.Realistic
	}
}

// ---- the platonic context bar -------------------------------------------------

// Section is a slice of the context bar (e.g. "grep/find", "code-gen"). Weight is
// its share of the whole bar; Σ weights across sections = 1. Weights come
// three-tier: population default → per-user background analysis → manual.
type Section struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Weight float64 `json:"weight"`
}

// Method (a recommendation / plan change / tool) declares, per section it touches,
// a remaining-fraction Band. A quality band q≥1 lifts useful-work-per-token — a
// method may consume more (r>1) yet win on q. Sections absent from BySection get
// the identity (no effect).
type Method struct {
	ID         string          `json:"id"`
	Label      string          `json:"label"`
	Plane      Plane           `json:"plane"`
	Provenance Provenance      `json:"provenance"`
	BySection  map[string]Band `json:"by_section"`
	Quality    *Band           `json:"quality,omitempty"` // nil ⇒ identity
}

// Evaluation is the result of evaluating a set of methods over a sectioned bar at
// one claim level.
type Evaluation struct {
	Remaining           float64            `json:"remaining"`            // R = Σ wᵢ·Πₖ rᵢₖ
	SavingsPct          float64            `json:"savings_pct"`          // 1 − R
	Multiplier          float64            `json:"multiplier"`           // 1 / R
	Quality             float64            `json:"quality"`              // Πₖ qₖ
	EffectiveEfficiency float64            `json:"effective_efficiency"` // E = q / R (north-star)
	PerSection          map[string]float64 `json:"per_section"`          // section id → remaining after all methods
}

// Evaluate is THE MASTER EQUATION. It evaluates methods over sections at one claim
// level:
//
//	section_remaining_i = Πₖ rᵢₖ        (compound all methods within the section)
//	R                   = Σᵢ wᵢ · section_remaining_i
//	p = 1 − R · m = 1 / R · q = Πₖ qₖ · E = q / R
//
// The same formula covers whole-bar, single-section, multi-section, compounding
// and per-user weights. Iteration order (sections in slice order, methods in slice
// order) is load-bearing: it makes the float result bit-identical to the TS mirror.
func Evaluate(sections []Section, methods []Method, claim Claim) Evaluation {
	perSection := make(map[string]float64, len(sections))
	R := 0.0
	for _, s := range sections {
		sr := 1.0
		for _, m := range methods {
			if band, ok := m.BySection[s.ID]; ok {
				sr *= bandVal(band, claim)
			}
		}
		perSection[s.ID] = sr
		R += s.Weight * sr
	}
	q := 1.0
	for _, m := range methods {
		if m.Quality != nil {
			q *= bandVal(*m.Quality, claim)
		}
	}
	return Evaluation{
		Remaining:           R,
		SavingsPct:          1 - R,
		Multiplier:          1 / R,
		Quality:             q,
		EffectiveEfficiency: q / R,
		PerSection:          perSection,
	}
}

// EvaluateBands evaluates all three claim levels at once — feeds the
// opt/real/proven bands on the Platonic Context Bar.
func EvaluateBands(sections []Section, methods []Method) (optimistic, realistic, proven Evaluation) {
	return Evaluate(sections, methods, ClaimOptimistic),
		Evaluate(sections, methods, ClaimRealistic),
		Evaluate(sections, methods, ClaimProven)
}

// NormalizeWeights scales section weights to sum to 1 (after a user manually
// adjusts one). A zero total is treated as 1 to avoid a divide-by-zero.
func NormalizeWeights(sections []Section) []Section {
	total := 0.0
	for _, s := range sections {
		total += s.Weight
	}
	if total == 0 {
		total = 1
	}
	out := make([]Section, len(sections))
	for i, s := range sections {
		s.Weight /= total
		out[i] = s
	}
	return out
}
