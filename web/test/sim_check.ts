// Proves the simulator's pure state layer (web/src/econ/sim.ts) against the REAL
// catalog (econ/mock.ts): drag-apply reflows the bar through the model, section-
// scoping narrows a method, no-op drops are rejected, quality-plane methods net a
// win, divider re-weighting renormalizes, and non-compounding routing overlaps are
// suppressed (no fabricated ×6). Run: bun web/test/sim_check.ts
import { evaluate } from '../src/econ/model.js';
import {
  MOCK_SECTIONS, MOCK_METHODS, apply, remove, canApply, effectiveMethods,
  methodBandFor, reweight, activeApplications, MIN_WEIGHT, type Applied,
} from '../src/econ/sim.js';

let failures = 0;
const approx = (a: number, b: number, eps = 1e-6) => Math.abs(a - b) < eps;
function assert(name: string, cond: boolean, got?: unknown) {
  if (cond) { console.log(`  ok  ${name}`); }
  else { console.log(`FAIL  ${name}${got !== undefined ? `  got=${JSON.stringify(got)}` : ''}`); failures++; }
}

const sections = MOCK_SECTIONS;
const catalog = MOCK_METHODS;
const method = (id: string) => catalog.find((m) => m.id === id)!;
const evalApplied = (applied: Applied[], claim: 'proven' | 'realistic' | 'optimistic' = 'realistic') => {
  const { active } = activeApplications(applied, catalog, sections);
  return evaluate(sections, effectiveMethods(active, catalog, sections), claim);
};

// --- catalog sanity: 20 recs, weights sum to 1, none 'measured' ---
assert('catalog has 20 recs', catalog.length === 20, catalog.length);
assert('section weights sum to 1', approx(sections.reduce((a, s) => a + s.weight, 0), 1));
assert('no method claims measured provenance', catalog.every((m) => m.provenance !== 'measured'));

// --- empty state ---
assert('empty ⇒ 0% savings', approx(evalApplied([]).savingsPct, 0));
assert('empty ⇒ ×1', approx(evalApplied([]).multiplier, 1));

// --- drag Semble onto grep/find ⇒ section remaining 0.20 (80% realistic), others untouched ---
const sembleGrep = apply([], 'semble', 'grepfind', catalog);
assert('apply semble adds one', sembleGrep.length === 1, sembleGrep);
assert('semble@grepfind remaining == 0.20', approx(evalApplied(sembleGrep).perSection.grepfind, 0.2));
assert('semble@grepfind leaves filereads untouched', approx(evalApplied(sembleGrep).perSection.filereads, 1));
assert('semble@grepfind overall savings == 14.4% (0.18×0.80)', approx(evalApplied(sembleGrep).savingsPct, 0.18 * 0.8), evalApplied(sembleGrep).savingsPct);

// --- semble whole-bar touches grepfind + filereads only ⇒ ~×1.33 (mock's cited figure) ---
const sembleBar = apply([], 'semble', 'bar', catalog);
assert('semble bar remaining grepfind 0.20', approx(evalApplied(sembleBar).perSection.grepfind, 0.2));
assert('semble bar remaining filereads 0.40', approx(evalApplied(sembleBar).perSection.filereads, 0.4));
assert('semble bar leaves overhead untouched', approx(evalApplied(sembleBar).perSection.overhead, 1));
assert('semble whole-bar multiplier ~= ×1.33', approx(evalApplied(sembleBar).multiplier, 1 / 0.754, 1e-3), evalApplied(sembleBar).multiplier);

// --- apply is idempotent per (method, scope) ---
assert('re-applying same scope is a no-op', apply(sembleGrep, 'semble', 'grepfind', catalog).length === 1);

// --- no-op guard: semble touches only grepfind+filereads, so a reasoning drop is rejected ---
assert('semble cannot apply to reasoning (no band)', !canApply(method('semble'), 'reasoning'));
assert('rejected drop leaves list empty', apply([], 'semble', 'reasoning', catalog).length === 0);
assert('methodBandFor null for untouched section', methodBandFor(method('semble'), 'reasoning') === null);

// --- quality plane: zenith spends MORE on reasoning (r>1) yet nets E>1 via quality ---
const zenith = apply([], 'zenith', 'reasoning', catalog);
assert('zenith raises reasoning remaining above 1 (spends more)', evalApplied(zenith).perSection.reasoning > 1);
assert('zenith still nets E>1 via quality', evalApplied(zenith).effectiveEfficiency > 1, evalApplied(zenith).effectiveEfficiency);

// --- compounding: two consumption methods on the same section multiply ---
const compound = apply(apply([], 'auto-compaction', 'reasoning', catalog), 'nexus', 'reasoning', catalog);
// (1-0.35)×(1-0.05) = 0.65×0.95 = 0.6175 remaining on reasoning.
assert('auto-compaction+nexus compound on reasoning', approx(evalApplied(compound).perSection.reasoning, 0.65 * 0.95), evalApplied(compound).perSection.reasoning);

// --- overlap suppression: two routing levers do NOT compound (no fabricated ×6) ---
const twoRouting = apply(apply([], 'claude-codex-deferral', 'bar', catalog), 'model-auto-select', 'bar', catalog);
const split = activeApplications(twoRouting, catalog, sections);
assert('both routing levers were applied', twoRouting.length === 2);
assert('one routing lever is suppressed', split.suppressed.length === 1, split.suppressed);
assert('the stronger (claude-codex-deferral) survives', split.active.some((a) => a.methodId === 'claude-codex-deferral'));
assert('the weaker (model-auto-select) is suppressed', split.suppressed.some((a) => a.methodId === 'model-auto-select'));
// The projected multiplier equals the stronger lever alone — never the product.
const soloStronger = evaluate(sections, effectiveMethods([{ methodId: 'claude-codex-deferral', scope: 'bar' }], catalog, sections), 'realistic');
assert('suppressed projection == stronger-alone (not the product)', approx(evalApplied(twoRouting).multiplier, soloStronger.multiplier));

// --- remove reverses an application ---
assert('remove drops the application', remove(sembleGrep, 'semble', 'grepfind').length === 0);

// --- reweight: divider moves weight across a boundary and renormalizes to 1 ---
const rw = reweight(sections, 0, 0.05);
assert('reweight keeps Σweights == 1', approx(rw.reduce((a, s) => a + s.weight, 0), 1));
assert('reweight grew section[0]', rw[0].weight > sections[0].weight, [rw[0].weight, sections[0].weight]);
assert('reweight shrank section[1]', rw[1].weight < sections[1].weight);
assert('reweight never drives a section below MIN_WEIGHT', reweight(sections, 0, 999)[1].weight >= MIN_WEIGHT - 1e-9);
assert('reweight out-of-range boundary is a no-op', reweight(sections, 99, 0.1) === sections);

console.log(failures === 0 ? `\nALL GREEN (sim state)` : `\n${failures} FAILED`);
if (failures > 0) process.exit(1);
