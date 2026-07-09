// Signals for the config editor surface. Kept SEPARATE from the fleet store's
// hero/summary signals so a preview ratio can never cross into the always-on
// dashboard hero (RES-3b substitution guard): the DiffView reads previewResult
// here; the hero reads fleetSummary in ../store.ts and never this module.

import { signal } from '@preact/signals';
import type {
  ConfigRevEntry,
  JSONSchema,
  LintError,
  PreviewResponse,
} from './model.js';
import { LRUConfigCache } from './model.js';

// The listed config revs + the org-default rev id (★ marker source).
export const configRevs = signal<ConfigRevEntry[]>([]);
export const orgDefaultId = signal<string>('');

// The openapi Policy JSON-schema — drives the SchemaForm + the client lint gate.
export const policySchema = signal<JSONSchema | undefined>(undefined);

// The editor's in-memory policy object. BOTH the SchemaForm and the Raw tab bind
// this SAME object, so unknown/forward-compat fields ride through untouched
// (VAL-CONFIG-007).
export const editorPolicy = signal<Record<string, unknown>>({ version: 2, tools: [] });
// The id of the base config rev being edited ("new" for a fresh draft) — the
// preview + diff baseline.
export const editorBaseId = signal<string>('new');

// Preview state (the DiffView reads these).
export const previewResult = signal<PreviewResponse | null>(null);
export const previewPending = signal<boolean>(false);
export const lintErrors = signal<LintError[]>([]);

// Assignment/approval feedback line.
export const configNotice = signal<string>('');

// True once the editor policy is edited and not yet saved — drives the dirty
// indicator, the lint-blocked Save gate, and the navigate-away guard
// (VAL-CONFIG-LINTGUARD-001). Reset on rev-load and on a successful save.
export const editorDirty = signal<boolean>(false);

// The immutable content-addressed rev cache, LRU-bounded at 128 (VAL-CONFIG-018).
export const configCache = new LRUConfigCache(128);

/** cacheRevs folds the freshly-listed revs into the LRU cache (content-addressed,
 * so a cached entry never goes stale). */
export function cacheRevs(revs: ConfigRevEntry[]): void {
  for (const r of revs) configCache.put(r.id, r);
}

// Diagnostics hook for browser/node evidence: read the live editor + preview +
// cache state without reaching into component internals (mirrors ../store.ts's
// __tokStore probe).
(globalThis as unknown as Record<string, unknown>).__tokConfig = {
  revs: () => configRevs.value,
  orgDefaultId: () => orgDefaultId.value,
  preview: () => previewResult.value,
  pending: () => previewPending.value,
  lintErrors: () => lintErrors.value,
  dirty: () => editorDirty.value,
  editorPolicy: () => editorPolicy.value,
  cacheSize: () => configCache.size,
  cacheKeys: () => configCache.keys(),
};
