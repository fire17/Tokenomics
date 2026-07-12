// FRONTEND V2 i18n (VAL-UI-007): ALL user-facing copy renders through t(key,params)
// against a lazy-swappable per-locale catalog. The `en` base ships in the initial
// bundle and is the fallback for any missing key — a raw key never reaches a user.
//
// The number/date/currency formatters are the PROVEN v1 Intl.* seam, re-exported so
// v2 carries no formatting library either (VAL-UI-008) — reuse, not a second copy.

export { fmtNumber, fmtPercent, fmtCurrency, fmtDate, setLocale } from '../../web/src/i18n.js';

export type Catalog = Record<string, string>;

// The `en` base catalog — the only catalog in the initial bundle.
export const en: Catalog = {
  // shell / nav
  'brand': 'Tokenomics',
  'brand.tag': 'command platform',
  'nav.pulse': 'Pulse',
  'nav.spend': 'Spend',
  'nav.levers': 'Levers',
  'nav.rollouts': 'Rollouts',
  'nav.fleet': 'Fleet',
  'nav.trust': 'Trust',
  'nav.org': 'Org',
  'nav.loopHint': 'Observe → Understand → Decide → Act → Verify',

  // the spine
  'spine.label': 'Fleet context bar — sectioned token consumption',
  'spine.cap': '{sections} sections · ×{mult} projected',

  // preview honesty
  'preview': 'preview',
  'preview.tip': 'Preview — mock data, not measured fleet figures. Wired surfaces show verbatim server numbers.',

  // pulse hub
  'pulse.title': 'Pulse',
  'pulse.sub': 'The command deck — one glance is fleet state.',
  'pulse.vitals': 'Projected economics',
  'pulse.mult': 'Efficiency multiplier',
  'pulse.multCap': 'your budget stretches this far',
  'pulse.savings': 'Savings',
  'pulse.effEff': 'Effective-efficiency E=q/R',
  'pulse.horizon': 'Useful horizon',
  'pulse.horizonValue': '{n} turns',
  'pulse.demoNote': 'Projection over a representative posture (Semble · cship · ponytail) on the population-default bar — not a measured fleet figure.',
  'pulse.barLabel': 'Expanded Platonic context bar',

  // generic hub empty state
  'hub.building': 'This hub is being built',
  'hub.buildingBody': '{hub} lands in a later wave. The scaffold, navigation, and the living context spine are real now; this hub renders honestly empty until its lane fills it.',
  'claim.proven': 'proven',
  'claim.realistic': 'realistic',
  'claim.optimistic': 'optimistic',
};

let active: Catalog = en;

/** Swap the active catalog (locale switch) without a rebuild. Pass null to
 *  restore the base `en` catalog. Missing keys always fall back to `en`. */
export function setCatalog(c: Catalog | null): void {
  active = c ? { ...en, ...c } : en;
}

/** Render a catalog key with {param} interpolation. An unknown key returns the
 *  key itself (never throws, never renders `undefined`). */
export function t(key: string, params?: Record<string, string | number>): string {
  let s = active[key] ?? en[key] ?? key;
  if (params) {
    for (const [k, v] of Object.entries(params)) {
      s = s.replace(new RegExp('\\{' + k + '\\}', 'g'), String(v));
    }
  }
  return s;
}
