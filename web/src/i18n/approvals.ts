// approvals view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the approvals view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const approvalsCatalog: Catalog = {
  'approvals.action_failed': '{action} failed: {status}',
  'approvals.action_failed_offline': '{action} failed (offline?).',
  'approvals.approve': 'Co-sign',
  'approvals.empty': 'No pending approvals.',
  'approvals.empty_hint': 'Fleet-wide deploys, org-default changes, and freezes land here for a second admin to co-sign.',
  'approvals.expired': 'expired',
  'approvals.expires_in': 'expires in {when}',
  'approvals.forbidden': 'Your role does not include approver access.',
  'approvals.heading': 'Pending approvals',
  'approvals.loading': 'Loading approvals…',
  'approvals.reject': 'Refuse',
  'approvals.target': 'target {target} · requested by',
  'approvals.title': 'Approvals',
  'approvals.you': ' (you)',
};
