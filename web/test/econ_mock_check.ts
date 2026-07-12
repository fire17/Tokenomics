// Exercises the econ MOCK layer (web/src/econ/mock.ts) + the mock-API
// (web/src/mockapi/index.ts): proves they compile, the section weights sum to 1,
// every catalog method is honestly provenanced (never 'measured'), a few methods
// evaluate to sane whole-bar numbers near their catalog headline, and each mock-API
// response carries preview:true. Run: bun web/test/econ_mock_check.ts
import { evaluate } from '../src/econ/model.js';
import { defaultSections, catalogMethods, methodById, previewEffective } from '../src/econ/mock.js';
import { fleetSpendSeries, tokenSeriesBySection, anomalies, budgetRunway } from '../src/mockapi/index.js';

let failures = 0;
const approx = (a: number, b: number, eps: number) => Math.abs(a - b) < eps;
function assert(name: string, cond: boolean, got?: unknown) {
  if (cond) { console.log(`  ok  ${name}`); }
  else { console.log(`FAIL  ${name}${got !== undefined ? `  got=${JSON.stringify(got)}` : ''}`); failures++; }
}

// --- sections ---
const wsum = defaultSections.reduce((a, s) => a + s.weight, 0);
assert('section weights sum to 1', approx(wsum, 1, 1e-9), wsum);
assert('6 sections', defaultSections.length === 6, defaultSections.length);

// --- provenance honesty: NOTHING is 'measured' ---
const measured = catalogMethods.filter((m) => m.provenance === 'measured');
assert('no method claims measured provenance', measured.length === 0, measured.map((m) => m.id));
assert('20 catalog methods mapped', catalogMethods.length === 20, catalogMethods.length);

// --- a few methods land near their catalog headline (realistic whole-bar) ---
const semble = evaluate(defaultSections, [methodById('semble')], 'realistic');
assert('semble realistic multiplier ~x1.33 (catalog x1.37)', approx(semble.multiplier, 1.33, 0.06), semble.multiplier);

const ponytail = evaluate(defaultSections, [methodById('ponytail')], 'realistic');
assert('ponytail realistic multiplier ~x1.12 (catalog x1.12)', approx(ponytail.multiplier, 1.12, 0.03), ponytail.multiplier);

const plan = evaluate(defaultSections, [methodById('plan-arbitrage')], 'realistic');
assert('plan-arbitrage realistic multiplier ~x25 (optimistic x40)', approx(plan.multiplier, 25, 1), plan.multiplier);

// --- zenith: token-negative (R>1) but quality-positive (E>1) ---
const zen = evaluate(defaultSections, [methodById('zenith')], 'realistic');
assert('zenith spends MORE tokens (R>1)', zen.remaining > 1, zen.remaining);
assert('zenith nets a win on effective-efficiency (E>1)', zen.effectiveEfficiency > 1, zen.effectiveEfficiency);

// --- compounding two independent levers (semble + ponytail) ---
const combo = evaluate(defaultSections, [methodById('semble'), methodById('ponytail')], 'realistic');
assert('semble+ponytail compound above either alone', combo.multiplier > semble.multiplier && combo.multiplier > ponytail.multiplier, combo.multiplier);

// --- mock-API surfaces all carry preview:true ---
const now = new Date('2026-07-12T00:00:00Z');
assert('fleetSpendSeries preview flag', fleetSpendSeries(30, now).meta.preview === true);
assert('fleetSpendSeries has 30 points', fleetSpendSeries(30, now).points.length === 30);
assert('tokenSeriesBySection preview flag', tokenSeriesBySection(30, now).meta.preview === true);
assert('anomalies preview flag', anomalies(now).meta.preview === true);
const runway = budgetRunway(15000, now);
assert('budgetRunway preview flag', runway.meta.preview === true);
assert('budgetRunway daysRemaining finite & positive', Number.isFinite(runway.daysRemaining) && runway.daysRemaining > 0, runway.daysRemaining);

// --- determinism: same seed -> same series ---
assert('fleetSpendSeries deterministic', fleetSpendSeries(30, now).totalUsd === fleetSpendSeries(30, now).totalUsd);

console.log('\n--- sample preview numbers ---');
console.log('semble E =', previewEffective('semble').toFixed(3), ' ponytail E =', previewEffective('ponytail').toFixed(3));
console.log('fleet 30d spend $', fleetSpendSeries(30, now).totalUsd, ' runway days', runway.daysRemaining);

console.log(failures === 0 ? `\nALL GREEN (econ mock)` : `\n${failures} FAILED`);
if (failures > 0) process.exit(1);
