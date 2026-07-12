// The economic model — the single source of truth for how Tokenomics turns
// recommendations into savings, multipliers, and effective-efficiency numbers.
//
// This is a CLIENT-SIDE MIRROR of the authoritative Go engine (internal/core/*),
// kept here so the what-if simulator re-flows the Platonic Context Bar in <16ms as
// you drag a recommendation onto a section — no server round-trip (latency is
// emotion). The Go engine stays authoritative for the snapshot; this mirror MUST
// produce identical numbers for the same inputs. Precedent: internal/server/friends
// mirrors internal/core/social without importing it.
//
// The one primitive everything derives from is the REMAINING FRACTION r = new/base
// ∈ (0,1] (values >1 are allowed for methods that deliberately spend MORE to buy
// quality). r is chosen over percent or multiplier because r is what COMPOUNDS by
// multiplication — percentages don't add, multipliers are unbounded, r just works.

// ---- the primitive + conversions ---------------------------------------------

/** Savings percent p (0..1) from a remaining fraction r. p = 1 - r. */
export const pctFromR = (r: number): number => 1 - r;
/** Efficiency multiplier m (budget stretches m×) from r. m = 1/r. */
export const multFromR = (r: number): number => 1 / r;
/** r from a savings percent p (0..1). 50% -> 0.5. */
export const rFromPct = (p: number): number => 1 - p;
/** r from an efficiency multiplier m. ×2 -> 0.5, ×40 -> 0.025. */
export const rFromMult = (m: number): number => 1 / m;
/** Multiplier from percent directly: 50% -> ×2 (NOT ×1.5), 90% -> ×10. */
export const multFromPct = (p: number): number => 1 / (1 - p);
/** Percent from multiplier directly: ×40 -> 0.975 (97.5%). */
export const pctFromMult = (m: number): number => 1 - 1 / m;

// ---- ranges: every claim is optimistic / realistic / proven-minimal ----------

/** A Band is an interval of remaining-fractions; proven is the most conservative
 *  (largest r / least savings), optimistic the most aggressive (smallest r). */
export interface Band {
  optimistic: number; // smallest r
  realistic: number;
  proven: number; // largest r (measured floor)
}

export type Provenance = 'measured' | 'assumed' | 'vendor-claimed';

/** Build a Band from a savings-percent range. rangeFromPct(0.6,0.8,0.9) => the
 *  proven claim is 60% (r .4), optimistic 90% (r .1). */
export const bandFromPct = (proven: number, realistic: number, optimistic: number): Band => ({
  proven: rFromPct(proven),
  realistic: rFromPct(realistic),
  optimistic: rFromPct(optimistic),
});
/** Build a Band from a multiplier range. bandFromMult(2,4,10). */
export const bandFromMult = (proven: number, realistic: number, optimistic: number): Band => ({
  proven: rFromMult(proven),
  realistic: rFromMult(realistic),
  optimistic: rFromMult(optimistic),
});
/** A method that doesn't touch a section: r = 1 in every band. */
export const identityBand = (): Band => ({ optimistic: 1, realistic: 1, proven: 1 });
/** A QUALITY band stores the yield multiplier q >= 1 DIRECTLY (not a remaining
 *  fraction) — the one place a Band's numbers mean "multiplier" not "remaining".
 *  qualityBand(1.2, 1.5, 2.0): proven q=1.2 .. optimistic q=2.0. */
export const qualityBand = (proven: number, realistic: number, optimistic: number): Band => ({
  proven, realistic, optimistic,
});

/** Multiply two bands band-wise (compounding within a section). */
export const composeBands = (a: Band, b: Band): Band => ({
  optimistic: a.optimistic * b.optimistic,
  realistic: a.realistic * b.realistic,
  proven: a.proven * b.proven,
});

// ---- the platonic context bar -------------------------------------------------

/** A section of the context bar (e.g. "grep/find", "code-gen", "reasoning").
 *  weight is its share of the whole bar; Σ weights across sections = 1. Weights
 *  come three-tier: population default -> per-user background analysis -> manual. */
export interface Section {
  id: string;
  label: string;
  weight: number;
}

/** A method (recommendation, plan change, tool) declares, per section it touches,
 *  a remaining-fraction Band. A quality band q >= 1 lifts useful-work-per-token
 *  (the "other side of the equation"): a method may consume more (r>1) yet win on q.
 *  plane distinguishes token reduction from price ($/token) reduction; both compound. */
export interface Method {
  id: string;
  label: string;
  plane: 'consumption' | 'price' | 'quality';
  provenance: Provenance;
  /** per-section remaining-fraction bands; sections absent => identity (no effect). */
  bySection: Record<string, Band>;
  /** quality yield band, q >= 1 (optional; identity if absent). Applied bar-wide. */
  quality?: Band;
}

/** Which of the three claim levels to read out. */
export type Claim = keyof Band; // 'optimistic' | 'realistic' | 'proven'

/** The result of evaluating a set of methods over a sectioned bar, at one claim level. */
export interface Evaluation {
  remaining: number; // R = Σ wᵢ · Πₖ rᵢₖ  (total remaining fraction of the bar)
  savingsPct: number; // 1 - R
  multiplier: number; // 1 / R
  quality: number; // Πₖ qₖ  (yield multiplier)
  effectiveEfficiency: number; // E = q / R  — the north-star
  perSection: Record<string, number>; // section id -> its remaining fraction after all methods
}

const bandVal = (b: Band, claim: Claim): number => b[claim];

/** THE MASTER EQUATION. Evaluate `methods` over `sections` at one claim level.
 *
 *   section_remaining_i = Πₖ rᵢₖ         (compound all methods within the section)
 *   R                   = Σᵢ wᵢ · section_remaining_i
 *   p = 1 − R   ·   m = 1 / R   ·   q = Πₖ qₖ   ·   E = q / R
 *
 * Same formula covers whole-bar, single-section, multi-section, compounding and
 * per-user weights. Price-plane methods are just more r's; a uniform price change
 * factors out cleanly. Quality methods contribute q (and may have r>1). */
export function evaluate(sections: Section[], methods: Method[], claim: Claim = 'realistic'): Evaluation {
  const perSection: Record<string, number> = {};
  let R = 0;
  for (const s of sections) {
    let sr = 1;
    for (const m of methods) {
      const band = m.bySection[s.id];
      if (band) sr *= bandVal(band, claim);
    }
    perSection[s.id] = sr;
    R += s.weight * sr;
  }
  let q = 1;
  for (const m of methods) {
    if (m.quality) q *= bandVal(m.quality, claim);
  }
  return {
    remaining: R,
    savingsPct: 1 - R,
    multiplier: 1 / R,
    quality: q,
    effectiveEfficiency: q / R,
    perSection,
  };
}

/** Evaluate all three claim levels at once — feeds the opt/real/proven bands on
 *  the Platonic Context Bar. */
export function evaluateBands(
  sections: Section[],
  methods: Method[],
): { optimistic: Evaluation; realistic: Evaluation; proven: Evaluation } {
  return {
    optimistic: evaluate(sections, methods, 'optimistic'),
    realistic: evaluate(sections, methods, 'realistic'),
    proven: evaluate(sections, methods, 'proven'),
  };
}

/** Normalize section weights to sum to 1 (after a user manually adjusts one). */
export function normalizeWeights(sections: Section[]): Section[] {
  const total = sections.reduce((a, s) => a + s.weight, 0) || 1;
  return sections.map((s) => ({ ...s, weight: s.weight / total }));
}
