// The what-if simulator's pure state layer — framework-free so the drag/apply/
// reweight interaction logic is provable under node (web/test/sim_check.ts) and
// the Preact view (web/src/views/simulator.tsx) is a thin render over it.
//
// All economics come from econ/model.ts — this file NEVER reimplements the math;
// it only decides which Method[] the model evaluates given what the user dragged.
// The catalog + population-default sections come from econ/mock.ts (LANE-MOCK's
// honest, doc-grounded mapping of the 20 built-in recs); this layer is
// catalog-agnostic and re-exports them under the sim's canonical names.

import { type Section, type Method, type Band, evaluate, normalizeWeights } from './model.js';
import { defaultSections, catalogMethods, overlapPairs } from './mock.js';

/** The population-default Platonic Context Bar and the 20-rec catalog the tray
 *  offers. Aliased so the view/tests have one stable import surface even if the
 *  mock source is later replaced by a live snapshot feed. */
export const MOCK_SECTIONS: Section[] = defaultSections;
export const MOCK_METHODS: Method[] = catalogMethods;

/** One application of a method, scoped either to a single section or the whole
 *  bar (a whole-bar drop applies every band the method declares). */
export interface Applied {
  methodId: string;
  scope: string; // section id, or 'bar'
}

/** methodBandFor returns the band a method contributes to a given section, or
 *  null if it does not touch it (a specific section band wins over an 'all' band,
 *  which the mock uses only in its unknown-method fallback). */
export function methodBandFor(m: Method, sectionId: string): Band | null {
  return m.bySection[sectionId] ?? m.bySection.all ?? null;
}

/** canApply reports whether dropping a method on a target does anything — a
 *  section drop needs a band for that section (or 'all'); a bar drop needs any
 *  band at all. Rejecting a no-op drop is the UX honesty (no silent nothing). */
export function canApply(m: Method, scope: string): boolean {
  if (scope === 'bar') return Object.keys(m.bySection).length > 0;
  return methodBandFor(m, scope) !== null;
}

/** effectiveMethods lowers the user's applied list into the Method[] the model
 *  evaluates. The model reads bands by LITERAL section id (no magic 'all' key),
 *  so this expands each application over the real section set: a 'bar' drop
 *  spreads the method across every section it touches; a section-scoped drop
 *  narrows to that one section. Quality is bar-wide, so a scoped consumption/
 *  price drop carries none. */
export function effectiveMethods(applied: Applied[], catalog: Method[], sections: Section[]): Method[] {
  const byId = new Map(catalog.map((m) => [m.id, m]));
  const out: Method[] = [];
  for (const a of applied) {
    const m = byId.get(a.methodId);
    if (!m) continue;
    const targets = a.scope === 'bar' ? sections.map((s) => s.id) : [a.scope];
    const bySection: Record<string, Band> = {};
    for (const id of targets) {
      const band = methodBandFor(m, id);
      if (band) bySection[id] = band;
    }
    if (Object.keys(bySection).length === 0) continue;
    out.push({
      id: a.scope === 'bar' ? m.id : `${m.id}@${a.scope}`,
      label: m.label,
      plane: m.plane,
      provenance: m.provenance,
      bySection,
      quality: a.scope === 'bar' || m.plane === 'quality' ? m.quality : undefined,
    });
  }
  return out;
}

/** activeApplications splits the applied list into what actually compounds vs.
 *  what is SUPPRESSED by a non-compounding overlap (routing levers that address
 *  the same underlying spend — overlapPairs, mirroring catalog.go IncompatibleWith).
 *  When both members of a pair are present the weaker (lower standalone whole-bar
 *  E) is suppressed, so the projection never dishonestly multiplies two ×3-ish
 *  routing levers into a fabricated ×6. The view badges the suppressed ones. */
export function activeApplications(
  applied: Applied[], catalog: Method[], sections: Section[],
): { active: Applied[]; suppressed: Applied[] } {
  const present = new Set(applied.map((a) => a.methodId));
  const suppressedIds = new Set<string>();
  const strength = (id: string): number => {
    const m = catalog.find((x) => x.id === id);
    return m ? evaluate(sections, [m], 'realistic').effectiveEfficiency : 0;
  };
  for (const [a, b] of overlapPairs) {
    if (present.has(a) && present.has(b)) {
      suppressedIds.add(strength(a) >= strength(b) ? b : a);
    }
  }
  return {
    active: applied.filter((a) => !suppressedIds.has(a.methodId)),
    suppressed: applied.filter((a) => suppressedIds.has(a.methodId)),
  };
}

/** apply adds a scoped method application if it is not already present and does
 *  something; returns a NEW list (pure). Idempotent per (methodId, scope). */
export function apply(applied: Applied[], methodId: string, scope: string, catalog: Method[]): Applied[] {
  const m = catalog.find((x) => x.id === methodId);
  if (!m || !canApply(m, scope)) return applied;
  if (applied.some((a) => a.methodId === methodId && a.scope === scope)) return applied;
  return [...applied, { methodId, scope }];
}

/** remove drops one scoped application; returns a NEW list. */
export function remove(applied: Applied[], methodId: string, scope: string): Applied[] {
  return applied.filter((a) => !(a.methodId === methodId && a.scope === scope));
}

/** reweight moves `delta` (a weight fraction, may be negative) from the section
 *  AFTER the boundary into the section BEFORE it, then renormalizes to sum 1.
 *  Both adjacent weights are floored at MIN_WEIGHT so a section never vanishes.
 *  This is what a draggable divider between section i and i+1 calls. */
export const MIN_WEIGHT = 0.02;
export function reweight(sections: Section[], boundary: number, delta: number): Section[] {
  if (boundary < 0 || boundary >= sections.length - 1) return sections;
  const next = sections.map((s) => ({ ...s }));
  const a = next[boundary];
  const b = next[boundary + 1];
  const give = Math.max(Math.min(delta, b.weight - MIN_WEIGHT), MIN_WEIGHT - a.weight);
  a.weight += give;
  b.weight -= give;
  return normalizeWeights(next);
}

export { overlapPairs };
