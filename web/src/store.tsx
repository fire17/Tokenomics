// Normalized client store: one Signal per entity, so an SSE patch to one dev
// re-renders exactly that dev's tile (sub-100ms interaction pattern), plus the
// app-level status signals (offline/staleness/live-stream state).
//
// The fleet snapshot is mirrored to localStorage so a server outage renders the
// last-cached fleet read-only with an amber "last synced" banner as a NORMAL
// state (SPA-018) — not a crash, not an error page.
import { signal, computed, type Signal } from '@preact/signals';
import type { DevState, FleetPage, FleetSummary } from './api.gen.js';
import { normalizeDev, normalizeTilePatch } from './fleetmodel.js';

// ---- normalized entities ------------------------------------------------------

// devSignals is the per-entity signal table; devIds is the render order.
const devSignals = new Map<string, Signal<DevState>>();
export const devIds = signal<string[]>([]);

/** devSignal returns the stable per-dev signal (created on first reference). */
export function devSignal(devId: string): Signal<DevState> {
  let s = devSignals.get(devId);
  if (!s) {
    s = signal<DevState>({ dev_id: devId } as DevState);
    devSignals.set(devId, s);
  }
  return s;
}

export const devCount = computed(() => devIds.value.length);

// fleetSummary is the server-computed cold-load summary block (RES-3b): the
// ABSOLUTE aggregate multiplier + KPI counts. It is rendered VERBATIM — the
// client NEVER recomputes the aggregate (VAL-FLEET-005). null = no summary
// yet ⇒ the hero renders "—" (VAL-FLEET-006).
export const fleetSummary = signal<FleetSummary | null>(null);

// previewFleetDelta holds the edit→preview FleetDelta RATIO — a DIFFERENT
// value from the summary's absolute figure. It lives in its own signal
// precisely so it can never cross into the hero (RES-3b substitution guard,
// VAL-FLEET-008); only the DiffView (config views) reads it.
export const previewFleetDelta = signal<number | null>(null);

// nextCursor drives "load more" paging on the fleet feed (VAL-FLEET-001).
export const nextCursor = signal<string | null>(null);

// freeze mirrors the org kill-switch state broadcast on the `freeze` SSE topic.
// The LAST-KNOWN state is persisted to localStorage so that when the server is
// unreachable (offline) the freeze surface still renders the last-known state
// with the control disabled — no optimistic freeze (VAL-DEPLOY-012/013).
const FREEZE_KEY = 'tokenomics.freeze.v1';

function loadFreeze(): { active: boolean; payload?: unknown } {
  try {
    const raw = typeof localStorage !== 'undefined' ? localStorage.getItem(FREEZE_KEY) : null;
    if (raw) {
      const v = JSON.parse(raw) as { active?: boolean; payload?: unknown };
      return { active: !!v.active, payload: v.payload };
    }
  } catch {
    // Private-mode / quota failure: last-known freeze is best-effort.
  }
  return { active: false };
}

export const freeze = signal<{ active: boolean; payload?: unknown }>(loadFreeze());

/** setFreeze updates the freeze signal AND persists the last-known state so it
 * survives a reload / server outage (VAL-DEPLOY-013). The `freeze` SSE event
 * carries {active,ttl_s,reason}; an `active:false` event lifts the freeze. */
export function setFreeze(active: boolean, payload?: unknown): void {
  freeze.value = { active, payload };
  try {
    if (typeof localStorage !== 'undefined') {
      localStorage.setItem(FREEZE_KEY, JSON.stringify({ active, payload }));
    }
  } catch {
    // best-effort persistence
  }
}

// skillContent is the in-memory CAS cache: content-addressed, so an entry can
// never go stale — cache-forever-by-hash (VAL-FLEET-025), LRU-bounded at 64
// entries / 8MB (VAL-FLEET-026). The implementation lives in ./skillcache;
// re-exported here so existing consumers keep their import path.
export { skillContent } from './skillcache.js';

// ---- connectivity / staleness ---------------------------------------------------

export const offline = signal(false);
export const lastSyncedAt = signal<number | null>(null);

// fleetEtag is the last-seen fleet ETag (drives If-None-Match warm loads).
export const fleetEtag = signal('');

// teamFilter narrows the fleet device list to one team_id ('' = all teams) —
// the Teams-tier fleet filter (VAL-SPA-TEAMS-UI-001). Client-side: team is a
// row attribute of the already-paged feed, not a server query.
export const teamFilter = signal('');

// Live-stream UX state (SPA-023 retry chip, SPA-026 coalescing chip).
export const sseStatus = signal<'closed' | 'connecting' | 'live' | 'retrying'>('closed');
export const retryDelayMs = signal(0);
export const coalescing = signal(false);

// ---- live activity feed (home overview) ----------------------------------------
// A small rolling log of human-readable rows PROJECTED from the SINGLE SSE
// stream (sse.ts pushes here as real topics arrive) plus local operator actions.
// It is a presentation convenience over the real event stream — never a second
// live channel, never a source of truth (the tiles/summary remain authoritative).
export interface LiveEvent {
  seq: number;
  kind: string; // color/topic key: deploy|approve|drift|revoke|mult|alert|freeze|enroll
  tag: string; // short uppercase label rendered in the feed gutter
  msg: string; // already-plain text (no HTML injected into the DOM)
  at: number; // epoch ms
}

export const liveEvents = signal<LiveEvent[]>([]);
const LIVE_MAX = 40;
let liveSeq = 0;

/** pushLiveEvent prepends one activity row (newest-first), capped at LIVE_MAX. */
export function pushLiveEvent(kind: string, tag: string, msg: string): void {
  liveSeq += 1;
  const ev: LiveEvent = { seq: liveSeq, kind, tag, msg, at: Date.now() };
  const next = [ev, ...liveEvents.value];
  if (next.length > LIVE_MAX) next.length = LIVE_MAX;
  liveEvents.value = next;
}

// ---- staged rollout live state (VAL-ROLLOUT-003/004) ----------------------------
// One RolloutState per assignment_id, folded from `rollout` SSE events. The rail
// reads its assignment's entry; a halt event flips halted+reason so the rail
// turns red with a freeze prompt. Kept in a signal-wrapped map so a rollout
// event advances exactly the rails watching that assignment.
import type { RolloutState, Progression } from './rolloutmodel.js';
import { rolloutFromEvent } from './rolloutmodel.js';

export const rollouts = signal<Record<string, RolloutState>>({});

/** applyRolloutEvent folds a `rollout` SSE payload into the per-assignment rail
 * state (VAL-ROLLOUT-003/004). It preserves the prior fill when a halt event
 * omits pct, and ignores a payload with no assignment_id. */
export function applyRolloutEvent(raw: unknown): void {
  const prev = ((): RolloutState | undefined => {
    if (raw && typeof raw === 'object') {
      const id = (raw as { assignment_id?: string }).assignment_id;
      if (id) return rollouts.value[id];
    }
    return undefined;
  })();
  const next = rolloutFromEvent(raw, prev);
  if (!next) return;
  rollouts.value = { ...rollouts.value, [next.assignment_id]: next };
}

// progression is the staged-rollout shape the spine ships (waves | rings),
// carried as data — the view reads .kind, never a hardcoded label
// (VAL-ROLLOUT-002). null until the spine reports one.
export const progression = signal<Progression | null>(null);

export function markOffline(): void {
  offline.value = true;
}

export function markOnline(): void {
  if (offline.value) offline.value = false;
}

/** stalenessLabel renders "last synced Nh ago" for the amber banner. */
export function stalenessLabel(now = Date.now()): string {
  const at = lastSyncedAt.value;
  if (!at) return 'never synced';
  const mins = Math.max(0, Math.round((now - at) / 60000));
  if (mins < 1) return 'last synced just now';
  if (mins < 60) return `last synced ${mins}m ago`;
  return `last synced ${Math.round(mins / 60)}h ago`;
}

// ---- snapshot + patch application ----------------------------------------------

const CACHE_KEY = 'tokenomics.fleet.v1';

/** applyFleetSnapshot replaces the normalized fleet from a full GET /v1/fleet
 * page and persists the offline cache. The first page carries the summary
 * block; it is stored verbatim. */
export function applyFleetSnapshot(page: FleetPage, persist = true): void {
  const ids: string[] = [];
  for (const dev of page.devs || []) {
    if (!dev || !dev.dev_id) continue;
    ids.push(dev.dev_id);
    devSignal(dev.dev_id).value = normalizeDev(dev);
  }
  // Drop devs that vanished from the snapshot.
  for (const known of Array.from(devSignals.keys())) {
    if (!ids.includes(known)) devSignals.delete(known);
  }
  devIds.value = ids;
  if (page.summary !== undefined) {
    fleetSummary.value = page.summary ?? null;
  }
  nextCursor.value = page.next || null;
  lastSyncedAt.value = Date.now();
  if (persist) persistCache();
}

/** appendFleetPage merges a follow-up cursor page (VAL-FLEET-001 paging) —
 * existing tiles stay untouched; new devs append in feed order. */
export function appendFleetPage(page: FleetPage): void {
  const ids = [...devIds.value];
  for (const dev of page.devs || []) {
    if (!dev || !dev.dev_id) continue;
    devSignal(dev.dev_id).value = normalizeDev(dev);
    if (!ids.includes(dev.dev_id)) ids.push(dev.dev_id);
  }
  devIds.value = ids;
  nextCursor.value = page.next || null;
  lastSyncedAt.value = Date.now();
  persistCache();
}

function persistCache(): void {
  try {
    const devs = devIds.value.map((id) => devSignal(id).value);
    localStorage.setItem(
      CACHE_KEY,
      JSON.stringify({
        at: Date.now(),
        etag: fleetEtag.value,
        devs,
        summary: fleetSummary.value,
      }),
    );
  } catch {
    // Quota/private-mode failure: offline cache is best-effort.
  }
}

/** loadCachedFleet hydrates the store from localStorage at boot so the app has
 * a renderable (possibly stale) fleet before the network answers — and after
 * the server dies (SPA-018). Returns the cached ETag, if any. */
export function loadCachedFleet(): string {
  try {
    const raw = localStorage.getItem(CACHE_KEY);
    if (!raw) return '';
    const cached = JSON.parse(raw) as {
      at: number;
      etag: string;
      devs: DevState[];
      summary?: FleetSummary | null;
    };
    if (!Array.isArray(cached.devs)) return '';
    applyFleetSnapshot(
      { devs: cached.devs, etag: cached.etag, generated_at: '', summary: cached.summary ?? null },
      false,
    );
    lastSyncedAt.value = cached.at || null;
    return cached.etag || '';
  } catch {
    return '';
  }
}

/** applyDevPatch merges a partial `fleet-tile` patch into the dev's signal —
 * the SSE patch layer's write path (exactly one Signal per event,
 * VAL-FLEET-010). Accepts both wire shapes via normalizeTilePatch. Unknown
 * devs are added. */
export function applyDevPatch(patch: Partial<DevState> & { dev_id: string }): void {
  const flat = normalizeTilePatch(patch);
  if (!flat) return;
  const s = devSignal(flat.dev_id);
  s.value = { ...s.value, ...flat };
  if (!devIds.value.includes(flat.dev_id)) {
    devIds.value = [...devIds.value, flat.dev_id];
  }
}

/** markDevRevoked flips a tile to its revoked state (greyed + lock) on the
 * `dev-revoked` topic — the tile STAYS on the board as an honest off-state
 * (VAL-FLEET-011); the aggregate correction arrives via the server's
 * `fleet-summary` broadcast, never client math. */
export function markDevRevoked(devId: string): void {
  applyDevPatch({ dev_id: devId, status: 'revoked' });
}

/** applyFleetSummary stores a server-pushed summary verbatim (the
 * `fleet-summary` SSE topic). */
export function applyFleetSummary(summary: FleetSummary): void {
  fleetSummary.value = summary;
}

/** removeDev drops a dev entirely (full-snapshot reconciliation path). */
export function removeDev(devId: string): void {
  devSignals.delete(devId);
  if (devIds.value.includes(devId)) {
    devIds.value = devIds.value.filter((id) => id !== devId);
  }
}

// Read-mostly diagnostics hook (browser-driven evidence). setPreviewDelta is
// the RES-3b guard probe (VAL-FLEET-008): it writes ONLY the preview-ratio
// signal — the same slot the config DiffView uses — never the summary, so
// evidence can prove the hero ignores it.
(globalThis as unknown as Record<string, unknown>).__tokStore = {
  summary: () => fleetSummary.value,
  previewDelta: () => previewFleetDelta.value,
  setPreviewDelta: (v: number | null) => {
    previewFleetDelta.value = v;
  },
  devCount: () => devIds.value.length,
  dev: (id: string) => devSignals.get(id)?.value ?? null,
};
