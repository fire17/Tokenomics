// CI check for FRONTEND V2 i18n (VAL-UI-007) on the real module web2/src/i18n.ts.
// A failed assertion exits non-zero. Run under node by the Go guard
// (cmd/tokenomicsd/w2v2_guard_test.go), same pattern as the v1 i18n check.
import { t, setCatalog, en } from '../src/i18n.js';
import { fmtNumber, fmtPercent, setLocale } from '../src/i18n.js';

function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    process.exit(1);
  }
}

// t() renders from the active catalog; {params} interpolate.
assert(t('nav.pulse') === 'Pulse', 'en catalog resolves a key');
assert(t('spine.cap', { sections: 6, mult: '1.42' }) === '6 sections · ×1.42 projected', 't() interpolates {params}');

// Catalog swap changes rendered copy without a rebuild; missing keys fall back to en.
setCatalog({ 'nav.pulse': 'Pouls' });
assert(t('nav.pulse') === 'Pouls', 'catalog swap changes rendered copy (VAL-UI-007)');
assert(t('nav.spend') === en['nav.spend'], 'missing key falls back to en, not a raw key');
setCatalog(null);
assert(t('nav.pulse') === 'Pulse', 'restoring the base catalog works');
assert(t('totally.unknown.key') === 'totally.unknown.key', 'unknown key returns the key, never throws');

// The Intl.* formatters are the reused v1 seam (VAL-UI-008) — locale-correct.
setLocale('en-US');
assert(fmtNumber(1234567) === '1,234,567', 'en-US grouping via Intl.NumberFormat');
assert(fmtPercent(42) === '42%', 'percent via Intl');
setLocale('en-US');

// Levers hub copy resolves + interpolates (VAL-UI-007) — the migrated simulator +
// catalog/plans/goal panels route ALL copy through t().
assert(t('levers.title') === 'Levers', 'levers hub key resolves');
assert(t('sim.heroCap').length > 0, 'migrated simulator copy resolves through t()');
assert(t('plane.price') === 'price', 'lever plane enum resolves through t()');
assert(t('levers.plans.stackSize', { n: 3, w: 1 }) === '3 applied · 1 weight edits', 'levers copy interpolates {params}');

// Rollouts hub copy resolves + interpolates (VAL-UI-007).
assert(t('rollouts.title') === 'Rollouts', 'rollouts hub key resolves');
assert(t('rollouts.blast.reach', { pct: '25%', n: 32 }) === '25% · 32 devices', 'rollouts copy interpolates {params}');

console.log('v2 i18n OK: t() catalog swap + fallback, Intl.* reused from v1, levers + rollouts copy (VAL-UI-007/008)');
