// Proves the econ model math (web/src/econ/model.ts) against the exact cases from
// the calc derivation: 50%->x2, compounding, the Semble sectioned example, x40 plan,
// and interval bands. Run: bun web/test/econ_model_check.ts
import {
  multFromPct, pctFromMult, evaluate, evaluateBands, bandFromPct, bandFromMult,
  qualityBand, identityBand, normalizeWeights, type Section, type Method,
} from '../src/econ/model.js';

let failures = 0;
const approx = (a: number, b: number, eps = 1e-9) => Math.abs(a - b) < eps;
function assert(name: string, cond: boolean, got?: unknown) {
  if (cond) { console.log(`  ok  ${name}`); }
  else { console.log(`FAIL  ${name}${got !== undefined ? `  got=${JSON.stringify(got)}` : ''}`); failures++; }
}

// --- scalar conversions ---
assert('50% savings == x2', approx(multFromPct(0.5), 2), multFromPct(0.5));
assert('90% savings == x10', approx(multFromPct(0.9), 10), multFromPct(0.9));
assert('x40 plan == 97.5% savings', approx(pctFromMult(40), 0.975), pctFromMult(40));
assert('x2 == 50%', approx(pctFromMult(2), 0.5));

// --- compounding: two 50% recs on the whole bar -> 75% / x4, NOT 100% ---
const oneSection: Section[] = [{ id: 'all', label: 'All', weight: 1 }];
const half = (id: string): Method => ({
  id, label: id, plane: 'consumption', provenance: 'measured',
  bySection: { all: bandFromPct(0.5, 0.5, 0.5) },
});
const twoHalves = evaluate(oneSection, [half('a'), half('b')]);
assert('two 50% recs compound to 75%', approx(twoHalves.savingsPct, 0.75), twoHalves.savingsPct);
assert('two 50% recs compound to x4', approx(twoHalves.multiplier, 4), twoHalves.multiplier);

// --- the Semble sectioned example: 90% on grep/find (15% of bar) -> ~13.5% / ~x1.156 ---
const bar: Section[] = normalizeWeights([
  { id: 'grepfind', label: 'grep/find', weight: 0.15 },
  { id: 'rest', label: 'everything else', weight: 0.85 },
]);
const semble: Method = {
  id: 'semble', label: 'Semble', plane: 'consumption', provenance: 'measured',
  bySection: { grepfind: bandFromPct(0.9, 0.9, 0.9) }, // 90% only on grep/find
};
const s = evaluate(bar, [semble]);
assert('Semble overall savings ~= 13.5%', approx(s.savingsPct, 0.135, 1e-6), s.savingsPct);
assert('Semble overall multiplier ~= x1.156', approx(s.multiplier, 1 / 0.865, 1e-6), s.multiplier);
assert('Semble grep/find section remaining == 0.10', approx(s.perSection.grepfind, 0.1), s.perSection.grepfind);
assert('Semble rest section untouched == 1.0', approx(s.perSection.rest, 1), s.perSection.rest);

// --- quality plane: a method that costs MORE tokens (r=1.2) but lifts yield q=1.5 nets a win ---
const qualityMethod: Method = {
  id: 'deepthink', label: 'more reasoning', plane: 'quality', provenance: 'assumed',
  bySection: { all: { proven: 1.2, realistic: 1.2, optimistic: 1.2 } }, // r=1.2 -> consumes 20% MORE
  quality: qualityBand(1.5, 1.5, 1.5), // q = 1.5 yield (stored directly)
};
const qeval = evaluate(oneSection, [qualityMethod]);
assert('quality method consumes more (R=1.2)', approx(qeval.remaining, 1.2, 1e-9), qeval.remaining);
assert('quality method E = q/R = 1.5/1.2 = 1.25 (net win)', approx(qeval.effectiveEfficiency, 1.25, 1e-9), qeval.effectiveEfficiency);

// --- bands: proven/realistic/optimistic separate cleanly ---
const ranged: Method = {
  id: 'r', label: 'ranged', plane: 'consumption', provenance: 'vendor-claimed',
  bySection: { all: bandFromPct(0.4, 0.6, 0.8) }, // proven 40% .. optimistic 80%
};
const b = evaluateBands(oneSection, [ranged]);
assert('proven band savings == 40%', approx(b.proven.savingsPct, 0.4), b.proven.savingsPct);
assert('realistic band savings == 60%', approx(b.realistic.savingsPct, 0.6), b.realistic.savingsPct);
assert('optimistic band savings == 80%', approx(b.optimistic.savingsPct, 0.8), b.optimistic.savingsPct);
assert('optimistic > realistic > proven', b.optimistic.multiplier > b.realistic.multiplier && b.realistic.multiplier > b.proven.multiplier);

// --- identity band is a no-op ---
const noop: Method = { id: 'n', label: 'noop', plane: 'consumption', provenance: 'measured', bySection: { all: identityBand() } };
assert('identity method changes nothing', approx(evaluate(oneSection, [noop]).savingsPct, 0));

console.log(failures === 0 ? `\nALL GREEN (${'econ model'})` : `\n${failures} FAILED`);
if (failures > 0) process.exit(1);
