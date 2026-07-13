// simulator view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the simulator view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const simulatorCatalog: Catalog = {
  'sim.title': 'What-if simulator',
  'sim.preview': 'projection',
  'sim.previewTip': 'Projection, not measured fleet data. The optimistic / realistic / proven bands are the honesty.',
  'sim.sub': 'The Platonic Context Bar — your token spend as one object. Drag a recommendation onto a section (or the whole bar) and watch it re-flow. Bands show the proven floor and the optimistic reach; nothing here is a measured fleet figure.',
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
  'sim.trayLabel': 'Recommendation tray',
  'sim.trayHeading': 'Recommendations',
  'sim.armHintRest': ' armed — activate a section or the whole-bar zone to apply. Esc to cancel.',
  'sim.provTip': 'Provenance: {prov}',
  'sim.clearApplied': 'Clear applied',
  'sim.resetWeights': 'Reset weights',
  'sim.adjustedSuffix': ' (adjusted)',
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
};
