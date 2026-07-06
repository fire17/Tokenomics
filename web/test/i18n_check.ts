// CI check for i18n + Intl (VAL-UI-007/008) on the REAL production module
// web/src/i18n.ts. A failed assertion exits non-zero.
import { t, setCatalog, setLocale, fmtNumber, fmtPercent, fmtCurrency, fmtDate, en } from '../src/i18n.js';

function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    process.exit(1);
  }
}

// VAL-UI-007: t() renders from the active catalog; params interpolate.
assert(t('rollout.title') === 'Staged rollout', 'en catalog resolves a key');
assert(t('rollout.pct', { pct: '42%' }) === '42% rolled out', 't() interpolates {params}');

// Swapping the active catalog changes rendered copy WITHOUT a rebuild — the
// swap-and-observe evidence. Missing keys fall back to en (never a raw key).
setCatalog({ 'rollout.title': 'Déploiement échelonné' });
assert(t('rollout.title') === 'Déploiement échelonné', 'catalog swap changes rendered copy (VAL-UI-007)');
assert(t('rollout.versions') === en['rollout.versions'], 'missing key falls back to en, not a raw key');
setCatalog(null); // restore
assert(t('rollout.title') === 'Staged rollout', 'restoring the base catalog works');
assert(t('totally.unknown.key') === 'totally.unknown.key', 'unknown key returns the key, never throws');

// VAL-UI-008: numbers/dates/currency via Intl.* (locale-correct), no format lib.
setLocale('en-US');
assert(fmtNumber(1234567) === '1,234,567', 'en-US thousands grouping via Intl.NumberFormat');
assert(fmtPercent(42) === '42%', 'percent via Intl (input is 0..100)');
assert(fmtCurrency(1234.5).includes('$') && fmtCurrency(1234.5).includes('1,234.50'), 'USD currency via Intl');
setLocale('de-DE');
assert(fmtNumber(1234567) === '1.234.567', 'de-DE grouping differs — locale-correct, not hardcoded');
const eur = fmtCurrency(1234.5, 'EUR');
assert(eur.includes('€') && eur.includes('1.234,50'), 'de-DE EUR formatting via Intl');
assert(fmtDate('not-a-date') === '—', 'invalid date → em dash, never NaN');
setLocale('en-US');

console.log('i18n OK: t() catalog swap + fallback, Intl.* number/percent/currency/date, no format lib (VAL-UI-007/008)');
