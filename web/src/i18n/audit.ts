// audit view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the audit view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const auditCatalog: Catalog = {
  'audit.chain_broken': 'chain BROKEN at #{at}',
  'audit.chain_intact': 'chain intact ✓',
  'audit.col_action': 'Action',
  'audit.col_actor': 'Actor',
  'audit.col_role': 'Role',
  'audit.col_seq': '#',
  'audit.col_target': 'Target',
  'audit.col_when': 'When',
  'audit.entries': '({total} entries)',
  'audit.export': 'Export JSON ({count})',
  'audit.filter_action': 'Filter action…',
  'audit.filter_actor': 'Filter actor…',
  'audit.filter_from': 'From date',
  'audit.filter_to': 'To date',
  'audit.forbidden': 'Your role does not include audit access (read_audit).',
  'audit.no_match': 'No entries match your filters. Clear them to see the full log.',
  'audit.empty': 'No governed actions recorded yet.',
  'audit.empty_hint':
    'Deploys, freezes, approvals, and consent changes are appended here — each one signed into a tamper-evident chain.',
  'audit.load_more': 'Load more',
  'audit.loading': 'Loading audit log…',
  'audit.log': 'Audit log',
  'audit.title': 'Audit',
  'audit.verify_chain': 'Verify chain',
  'audit.verify_failed': 'verify failed',
};
