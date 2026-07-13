// fleet view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the fleet view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const fleetCatalog: Catalog = {
  'fleet.drawer.activeRecs': 'Active recs',
  'fleet.drawer.appliedRev': 'Applied rev',
  'fleet.drawer.applyErrors': 'Apply errors',
  'fleet.drawer.build': 'Build',
  'fleet.drawer.cli': 'CLI',
  'fleet.drawer.consent': 'Consent',
  'fleet.drawer.converged': 'converged',
  'fleet.drawer.desiredRev': 'Desired rev',
  'fleet.drawer.close': 'Close device details',
  'fleet.drawer.drift': 'Drift',
  'fleet.drawer.driftValue': 'DRIFT — applied ≠ desired',
  'fleet.drawer.lastReport': 'Last report',
  'fleet.drawer.lastSynced': 'Last synced',
  'fleet.drawer.multiplier': 'Multiplier',
  'fleet.drawer.status': 'Status',
  'fleet.drawer.version': 'Version',
  'fleet.empty.askAdmin': 'Ask an owner/admin to mint an enrollment token.',
  'fleet.empty.body': 'Enroll your first device to light up the heatboard. Mint a single-use enrollment token and run the install command on the device.',
  'fleet.empty.createToken': 'Create enrollment token',
  'fleet.empty.expires': 'Expires',
  'fleet.empty.installCmd': 'Install command',
  'fleet.empty.mint_failed': 'Could not mint a token. Retry in a moment.',
  'fleet.empty.shownOnce': 'Shown once — copy it now. It is not stored anywhere.',
  'fleet.empty.title': 'No devices enrolled yet',
  'fleet.empty.token': 'Token',
  'fleet.hero.devsWeighted': '{count} devs · token-weighted',
  'fleet.hero.noData': 'no fleet data',
  'fleet.kpi.applyErrors': 'apply errors',
  'fleet.kpi.drift': 'drift',
  'fleet.kpi.freeze': 'freeze',
  'fleet.kpi.freezeOff': 'off',
  'fleet.kpi.frozen': 'FROZEN',
  'fleet.kpi.onLatest': 'on latest',
  'fleet.kpi.online': 'online',
  'fleet.kpi.pendingRollout': 'pending rollout',
  'fleet.kpi.revoked': 'revoked',
  'fleet.kpi.stale': 'stale',
  'fleet.loadMore': 'Load more devices',
  'fleet.teamFilter.label': 'Team',
  'fleet.teamFilter.all': 'All teams',
  'fleet.teamFilter.empty': 'No devices in team {team}.',
  'fleet.tile.consentOff': 'telemetry off / consent revoked — no fresh data',
  'fleet.tile.driftBadge': '▲ drift',
  'fleet.tile.pendingConsent': 'awaiting consent',
};
