// deploy view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the deploy view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const deployCatalog: Catalog = {
  'deploy.approvals.actionFailed': '{action} failed: {status}',
  'deploy.approvals.actionFailedOffline': '{action} failed (offline?).',
  'deploy.approvals.approve': 'Approve',
  'deploy.approvals.cosignTitle': 'Co-sign this fleet-wide change',
  'deploy.approvals.distinctRequired': 'four-eyes: a distinct approver is required (server-enforced).',
  'deploy.approvals.empty': 'No pending fleet-wide requests.',
  'deploy.approvals.reject': 'Reject',
  'deploy.approvals.target': 'target {target} · requested by',
  'deploy.approvals.title': 'Pending approvals',
  'deploy.approvals.you': ' (you)',
  'deploy.assign.allDevices': 'All devices (fleet-wide — four-eyes)',
  'deploy.assign.cadence': 'Cadence (how often)',
  'deploy.assign.chooseConfigRev': '— choose config rev —',
  'deploy.assign.chooseDevice': '— choose device —',
  'deploy.assign.configRevision': 'Config revision',
  'deploy.assign.created': 'Assignment created.',
  'deploy.assign.deployMode': 'Deploy mode',
  'deploy.assign.device': 'Device',
  'deploy.assign.disabledTitle': 'Deploy controls are disabled (fleet frozen or offline)',
  'deploy.assign.failed': 'Assign failed: {reason}',
  'deploy.assign.failedNetwork': 'Assignment failed — check your connection and retry.',
  'deploy.assign.failedOffline': 'Assign failed (offline?).',
  'deploy.assign.modeManual': 'Manual (deploy on demand)',
  'deploy.assign.modePeriodic': 'Periodic (server-fired on a cadence)',
  'deploy.assign.oneDevice': 'One device',
  'deploy.assign.queued': 'Fleet-wide assignment queued — a distinct admin must approve (four-eyes).',
  'deploy.assign.submitAll': 'Assign to all (request approval)',
  'deploy.assign.submitDevice': 'Assign to device',
  'deploy.assign.target': 'Target',
  'deploy.assign.title': 'Assign a configuration',
  'deploy.assign.windowLegend': 'Deploy window (quiet hours — WHEN a run may fire)',
  'deploy.forbidden': 'Your role does not include deploy access.',
  'deploy.heading': 'Deploy',
  'deploy.loading': 'Loading deploy surface…',
  'deploy.history.colBy': 'By',
  'deploy.history.colConfigRev': 'Config rev',
  'deploy.history.colMode': 'Mode',
  'deploy.history.colTarget': 'Target',
  'deploy.history.colWhen': 'When',
  'deploy.history.empty': 'No deploys yet.',
  'deploy.history.title': 'Deploy history',
  'deploy.list.colCadence': 'Cadence',
  'deploy.list.colConfigRev': 'Config rev',
  'deploy.list.colMode': 'Mode',
  'deploy.list.colNextRun': 'Next run',
  'deploy.list.colState': 'State',
  'deploy.list.colTarget': 'Target',
  'deploy.list.colWindow': 'Window',
  'deploy.list.delete': 'Delete',
  'deploy.list.deleteFailed': 'Could not remove the assignment — it is still active. Retry.',
  'deploy.list.deploy': 'Deploy',
  'deploy.list.deployDisabledTitle': 'Deploy disabled (fleet frozen or offline)',
  'deploy.list.deployFailed': 'deploy failed: {status}',
  'deploy.list.deployFailedOffline': 'deploy failed (offline?).',
  'deploy.list.deployNowTitle': 'Deploy this assignment now',
  'deploy.list.deployed': 'Deployed.',
  'deploy.list.empty': 'No assignments yet.',
  'deploy.list.pendingBlocked': 'Assignment is pending approval — deploy blocked until approved.',
  'deploy.list.title': 'Assignments',
  'deploy.surfaceUnavailable': 'Deploy surface unavailable.',
  'deploy.window-end': 'Deploy window end (HH:MM)',
  'deploy.window-start': 'Deploy window start (HH:MM)',
  'deploy.window-tz': 'Deploy window timezone',
};
