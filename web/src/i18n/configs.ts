// configs view catalog fragment (VAL-UI-007, board #15).
//
// These strings were MOVED verbatim out of the base `en` catalog: every key here is
// referenced ONLY by the configs view, which is a dynamic-import chunk (lazyviews.tsx).
// The base catalog shipped all 562 keys on first paint — 28 KB raw, larger than
// preact itself — to render a landing route that uses ~160 of them.
//
// The view module imports this fragment and merges it via addCatalog() at CHUNK-EVAL
// time, i.e. before any of its components render. t() falls back to `en` anyway, so
// there is no async loader, no race, and no window in which a raw key could reach a
// user. Locale swaps are unaffected: setCatalog() still layers over `en`, and t()
// resolves active[key] ?? en[key].
import type { Catalog } from '../i18n.js';

export const configsCatalog: Catalog = {
  'configs.and-more': '…and {count} more',
  'configs.array-summary': '{count} item(s) — edit in Raw JSON',
  'configs.assign-title': 'Org default assignment',
  'configs.choose-rev': '— choose a config rev —',
  'configs.clear-default': 'Clear default',
  'configs.co-sign': 'Co-sign',
  'configs.computing': 'Computing preview…',
  'configs.delete': 'Delete',
  'configs.devices-affected': 'device(s) affected',
  'configs.draft': 'draft',
  'configs.edit': 'Edit',
  'configs.edit-to-preview': 'Edit the policy to preview its impact.',
  'configs.empty': 'No configs yet — author one in the editor.',
  'configs.initiated-by': '· initiated by',
  'configs.lint-invalid': 'Policy invalid — fix to preview:',
  'configs.loading': 'Loading configs…',
  'configs.name-label': 'Config name',
  'configs.named-configs': 'Named configs',
  'configs.no-changes': 'No policy changes.',
  'configs.object-summary': 'object — edit in Raw JSON',
  'configs.pending-approvals': 'Pending four-eyes approvals',
  'configs.per-device-impact': 'Per-device impact',
  'configs.raw-invalid': 'Invalid JSON — {detail}',
  'configs.raw-json-label': 'Policy JSON (advanced editor)',
  'configs.rollback': 'Rollback',
  'configs.rollback-confirm-body': 'Re-assign rev {rev} ({name}) as the org default and re-issue every device with a re-signed desired state. The rev chain is not altered.',
  'configs.rollback-title': 'Re-assign this prior revision as the org default (re-signed, audited)',
  'configs.save': 'Save config',
  'configs.schema-unavailable': 'Schema unavailable — use the Raw JSON tab.',
  'configs.set-default': 'Set as org default',
  'configs.set-default-confirm-body': 'This promotes the selected config revision to the fleet-wide org default. It requires a distinct approver to co-sign (four-eyes).',
  'configs.clear-default-confirm-body': 'This clears the fleet-wide org default. It requires a distinct approver to co-sign (four-eyes).',
  'configs.clear-default-confirm-title': 'Clear org default?',
  'configs.tab-form': 'Form',
  'configs.tab-raw': 'Raw JSON',
  'configs.title': 'Configs',
  'configs.unsaved': '● unsaved edits',
  'configs.unsaved-guard': 'You have unsaved config edits. Discard them and leave?',
};
