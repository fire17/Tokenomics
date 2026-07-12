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
  'pulse.bandReach': 'optimistic ↔ proven reach',
  'claim.label': 'Claim',

  // burn-vs-budget vital
  'pulse.burn': 'Burn vs budget',
  'pulse.burnRunway': '{n}-day runway',

  // live fleet spend sparkline
  'pulse.spend.title': 'Fleet spend',
  'pulse.spend.live': 'live',
  'pulse.spend.tokens': '{n} tokens sampled',
  'pulse.spend.coverage': 'coverage: {status}',
  'pulse.spend.since': ' · since {date}',
  'pulse.spend.empty': 'No fleet usage reported yet',
  'pulse.spend.emptyBody': 'Devices that enroll and consent to usage sharing will populate this series.',
  'pulse.spend.unavail': 'Fleet spend unavailable',
  'pulse.spend.unavailBody': 'Sign in as an admin to see live fleet usage.',
  'pulse.spend.retry': 'Retry',
  'pulse.spend.loading': 'Loading fleet spend…',

  // anomaly rail
  'pulse.anomalies': 'Anomaly rail',
  'pulse.anomaliesEmpty': 'No anomalies flagged',
  'pulse.anomalyZ': '{z}σ above baseline',
  'pulse.drill': 'Drill',

  // next-best-action
  'pulse.nba': 'Next best action',
  'pulse.nbaBody': 'Apply {method} — projected ×{eff} effective on the default bar.',
  'pulse.nbaCta': 'Open in Levers',

  // fleet activity feed
  'pulse.activity': 'Fleet activity',
  'pulse.activityEmpty': 'No recent activity',
  'pulse.ago': '{n}m ago',

  // generic hub empty state
  'hub.building': 'This hub is being built',
  'hub.buildingBody': '{hub} lands in a later wave. The scaffold, navigation, and the living context spine are real now; this hub renders honestly empty until its lane fills it.',
  'claim.proven': 'proven',
  'claim.realistic': 'realistic',
  'claim.optimistic': 'optimistic',

  // levers hub — header + shared enums
  'levers.title': 'Levers',
  'levers.sub': 'The deciding hub — every method as a lever you can weigh, stack, and prove. Arm a lever and apply it to a bar section (or the whole bar); the projection re-flows. Bands are the honesty; nothing here is a measured fleet figure.',
  'plane.consumption': 'consumption',
  'plane.price': 'price',
  'plane.quality': 'quality',
  'prov.measured': 'measured',
  'prov.assumed': 'assumed',
  'prov.vendor-claimed': 'vendor-claimed',
  'levers.status.idea': 'idea',
  'levers.status.installable': 'installable',
  'levers.status.installed': 'installed',
  'levers.status.measured': 'measured',

  // levers — catalog
  'levers.catalog.heading': 'Catalog',
  'levers.catalog.sub': '{n} methods. Each card shows the bar sections it touches, its proven→optimistic band, plane, and provenance. Arm one, then apply it on the bar above.',
  'levers.card.aria': '{label}: {plane} lever, {prov}. Realistic ×{mult}. Activate to arm.',
  'levers.card.touches': 'Touches',
  'levers.card.wholeBar': 'whole bar',
  'levers.card.band': 'proven ×{proven} · realistic ×{real} · optimistic ×{opt}',
  'levers.card.arm': 'Arm',
  'levers.card.armed': 'Armed',
  'levers.card.lifecycleAria': 'Lifecycle stage: {stage} (mock — install + measurement land when the engine wires per-user state)',

  // levers — plans
  'levers.plans.heading': 'Plans',
  'levers.plans.sub': 'Name and save this lever stack, compare saved plans, and hand one to Rollouts.',
  'levers.plans.nameLabel': 'Plan name',
  'levers.plans.namePlaceholder': 'e.g. Q3 routing + hygiene',
  'levers.plans.save': 'Save current stack',
  'levers.plans.saveEmpty': 'Apply a lever first',
  'levers.plans.stackSize': '{n} applied · {w} weight edits',
  'levers.plans.empty': 'No saved plans yet. Build a stack on the bar, name it, and save.',
  'levers.plans.compareHeading': 'Compare',
  'levers.plans.colPlan': 'Plan',
  'levers.plans.colLevers': 'Levers',
  'levers.plans.colMult': '× ({claim})',
  'levers.plans.colSave': 'Savings',
  'levers.plans.colE': 'E = q/R',
  'levers.plans.load': 'Load',
  'levers.plans.delete': 'Delete',
  'levers.plans.deleteAria': 'Delete plan {name}',
  'levers.plans.loadAria': 'Load plan {name} onto the bar',
  'levers.plans.hand': 'Hand to Rollouts →',
  'levers.plans.handAria': 'Hand plan {name} to Rollouts',
  'levers.plans.handTip': 'Opens Rollouts carrying this plan id (Rollouts consumes it in a later wave).',
  'levers.plans.savedAt': 'saved {when}',
  'levers.plans.note': 'Plans are stored in this browser only (a server-backed plan store is a later wave).',

  // levers — goal path
  'levers.goal.heading': 'Goal path',
  'levers.goal.sub': 'Set a target multiplier by a date; the hub shows the gap and which unapplied levers close it (greedy by realistic band).',
  'levers.goal.targetLabel': 'Target multiplier ×',
  'levers.goal.byDateLabel': 'by date',
  'levers.goal.current': 'Current projection',
  'levers.goal.gap': 'Gap to target: ×{gap} ({by})',
  'levers.goal.reached': 'Target already reached at the current stack.',
  'levers.goal.closeWith': 'These unapplied levers close the gap:',
  'levers.goal.unreachable': 'The full catalog reaches ×{max} — short of the target. Closest set shown.',
  'levers.goal.applyPath': 'Apply this path',
  'levers.goal.applyAria': 'Apply the {n} levers that close the goal gap',
  'levers.goal.none': 'Set a target above the current projection to see a path.',
  'levers.goal.note': 'A projection over the population-default bar — the proven/realistic/optimistic bands are the honesty, never a measured claim.',

  // migrated what-if simulator (v1 web/src/i18n.ts sim.* copy, verbatim)
  'sim.barLabel': 'Platonic context bar — weighted sections with remaining-fraction bands',
  'sim.cellLabel': '{label}: {weight} of context, {saved} saved (realistic).',
  'sim.cellArm': ' Activate to apply the armed recommendation here.',
  'sim.overTip': 'This method spends more here to buy quality — a net win shows up in Effective-efficiency.',
  'sim.over': '▲ spends more',
  'sim.removeFromSection': 'Remove {method} from {section}',
  'sim.removeFromBar': 'Remove {method} from the whole bar',
  'sim.supersededTip': 'Superseded by an overlapping routing lever — not compounded',
  'sim.remove': 'Remove',
  'sim.dividerLabel': 'Weight boundary between {a} and {b}',
  'sim.barDropApply': 'Apply the armed recommendation to the whole bar',
  'sim.barDropLabel': 'Whole-bar drop zone',
  'sim.barDropArmed': 'Drop here to apply across every section →',
  'sim.barDropIdle': 'Whole-bar effects land here (price cuts, model right-size)',
  'sim.wholeBar': 'Whole-bar:',
  'sim.notCompounded': 'Not compounded:',
  'sim.suppressedNote': '— these address the same underlying spend as a stronger applied lever, so the projection keeps only the stronger (mirrors the engine’s non-compounding rule). Honest math, not a fabricated stack.',
  'sim.legendConsumed': 'consumed (best case)',
  'sim.legendReach': 'opt↔proven reach',
  'sim.legendSaved': 'guaranteed saved',
  'sim.legendRealistic': 'realistic edge',
  'sim.clearApplied': 'Clear applied',
  'sim.resetWeights': 'Reset weights',
  'sim.adjustedSuffix': ' (adjusted)',
  'sim.armHintRest': ' armed — activate a section or the whole-bar zone to apply. Esc to cancel.',
  'sim.footBold': 'population default',
  'sim.footPre': 'Weights are the ',
  'sim.footPost': '; drag a divider or arrow-key a boundary to set your own override (a per-user background-analysis tier is future work). Recommendation numbers are a projection — the proven/realistic/optimistic bands are the honesty, never a measured claim.',
  'sim.vitalsLabel': 'Projected economics',
  'sim.heroAria': 'Efficiency multiplier {mult} times',
  'sim.heroCap': 'efficiency multiplier · your budget stretches this far',
  'sim.savings': 'Savings',
  'sim.effEff': 'Effective-efficiency E=q/R',
  'sim.runway': 'Runway',
  'sim.runwayValue': '{n} days',
  'sim.runwaySub': 'on a {n}-day budget',
  'sim.claimLevel': 'Claim level',
  'sim.armHint': '{method} armed',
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
