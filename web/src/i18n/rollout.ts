// rollout view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the rollout view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const rolloutCatalog: Catalog = {
  'rollout.total': '{count} devices',
  'rollout.progression': 'Progression',
  'rollout.stage': 'Stage {n}',
  'rollout.halt_reason': 'Reason: {reason}',
  'rollout.freeze_action': 'Freeze fleet',
  'rollout.freeze_confirm_body': 'This halts config rollout to every device until an admin lifts the freeze — each device stops receiving new desired state.',
  'rollout.freeze_confirm_title': 'Freeze the entire fleet?',
  'rollout.freeze_prompt': 'Freeze the fleet to stop further rollout',
  'rollout.drift_count': '{count} devices drifted',
  'rollout.pending_overlay': '{count} pending update',
  'rollout.no_progression': 'No progression data yet.',
  'rollout.no_rollout': 'No active rollout',
  'rollout.rail_label': 'Rollout progress',
};
