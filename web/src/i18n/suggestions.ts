// suggestions view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the suggestions view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const suggestionsCatalog: Catalog = {
  'suggestions.accept': 'Accept',
  'suggestions.accept_confirm_body': 'Accepting writes a config draft from this suggestion (audited).',
  'suggestions.accept_confirm_title': 'Accept this suggestion?',
  'suggestions.accepted': 'Accepted — draft written (audited).',
  'suggestions.loading': 'Loading suggestions…',
  'suggestions.action_failed': '{action} failed: {status}',
  'suggestions.action_failed_offline': '{action} failed (offline?).',
  'suggestions.forbidden': 'Your role does not include config-write access.',
  'suggestions.empty_hint': 'When a device proposes a savings recommendation, it lands here for review before it reaches the fleet.',
  'suggestions.none_pending': 'No pending suggestions.',
  'suggestions.pending_count': '({count} pending)',
  'suggestions.reject': 'Reject',
  'suggestions.rejected': 'Rejected (audited).',
  'suggestions.review': 'Suggestion review',
  'suggestions.title': 'Suggestions',
};
