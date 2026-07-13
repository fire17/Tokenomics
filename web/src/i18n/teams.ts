// teams view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the teams view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const teamsCatalog: Catalog = {
  'teams.title': 'Teams',
  'teams.loading': 'Loading admins…',
  'teams.forbidden': 'Managing admins requires the manage_admins capability.',
  'teams.rosterHeading': 'Teams',
  'teams.adminsHeading': 'Admins',
  'teams.empty': 'No teams yet — assign a team to an admin or enroll a device with a team.',
  'teams.devCount': '{count} devices',
  'teams.viewInFleet': 'View in fleet',
  'teams.scopedHint': 'Team-scoped roles (team-admin, approver) act only within their delegated teams; "*" grants fleet scope.',
  'teams.scope': 'teams: {teams}',
  'teams.scopeNone': 'no delegated teams',
  'teams.noScopeWarn': 'Team-scoped role with no teams — cannot target anything (fails closed).',
  'teams.assign': 'Assign teams',
  'teams.save': 'Save',
  'teams.cancel': 'Cancel',
  'teams.placeholder': 'team-a, team-b or *',
  'teams.inputLabel': 'Delegated teams for {sub}',
  'teams.saveFailed': 'Save failed ({status}).',
  'teams.saveOffline': 'Save failed (offline?).',
};
