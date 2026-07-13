// usage view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the usage view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const usageCatalog: Catalog = {
  'usage.by-model': 'By model',
  'usage.by-model-empty': 'No usage reported by any consenting device.',
  'usage.consumers-empty': 'No per-device usage available.',
  'usage.derived-cost': 'derived cost',
  'usage.loading': 'Loading roll-up…',
  'usage.loading-short': 'Loading…',
  'usage.reported-window': 'reported window',
  'usage.th-agent': 'Agent',
  'usage.th-cli': 'CLI',
  'usage.th-cost': 'Cost',
  'usage.th-device': 'Device',
  'usage.th-devices': 'Devices',
  'usage.th-input': 'Input',
  'usage.th-model': 'Model',
  'usage.th-output': 'Output',
  'usage.th-tokens': 'Tokens',
  'usage.th-total': 'Total',
  'usage.title': 'Fleet usage & cost',
  'usage.top-consumers': 'Top consumers',
  'usage.total-tokens': 'total tokens',
  'usage.version-drift': 'Version drift',
};
