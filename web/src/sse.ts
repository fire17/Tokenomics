// The app's SINGLE live channel: one SSE stream of /v1/fleet/events for the
// whole app, all topics demultiplexed by event type (SPA-021). Views that need
// live data acquire()/release() the stream; the connection closes when the last
// consumer unmounts (SPA-022).
//
// Implemented over fetch + a hand-rolled SSE parser rather than the native
// EventSource object, because three contracted behaviors are impossible with
// the native API together: a capped-exponential ±25%-jitter reconnect schedule
// (SPA-023 — native retry is a fixed interval), sending the Last-Event-ID
// header on OUR reconnects (SPA-024 — a re-created EventSource drops it), and
// observing/logging UNKNOWN event types (SPA-020 — EventSource only delivers
// named events you subscribed to). Semantics (id/event/data frames,
// Last-Event-ID resume) match the EventSource protocol exactly, and the app
// still holds exactly one live stream.
import {
  applyDevPatch,
  applyFleetSnapshot,
  applyFleetSummary,
  coalescing,
  markDevRevoked,
  markOffline,
  markOnline,
  pushLiveEvent,
  retryDelayMs,
  setFreeze,
  sseStatus,
  applyRolloutEvent,
} from './store.jsx';
import { normalizeTilePatch } from './fleetmodel.js';
import { getFleet } from './api.js';
import type { FleetSummary } from './api.gen.js';

// Reconnect schedule (SPA-023): initial 1s, ×2 per attempt, capped at 30s,
// ±25% jitter.
const BACKOFF_INITIAL_MS = 1000;
const BACKOFF_MAX_MS = 30000;
const BACKOFF_FACTOR = 2;
const BACKOFF_JITTER = 0.25;

// Resume-gap limits (SPA-025): a resume that skipped more than GAP_EVENTS
// events, or a disconnect longer than GAP_MS, discards the partial stream and
// does a full fleet refetch before re-opening.
const GAP_EVENTS = 256;
const GAP_MS = 120_000;

// Coalescing queue bound (SPA-026): keep-latest per dev_id, at most QUEUE_MAX
// pending devs; saturation drops the oldest-non-latest and flags "coalescing".
const QUEUE_MAX = 512;
// Patches applied per animation frame — the drain pace that keeps a flood from
// blocking the frame budget.
const DRAIN_PER_FRAME = 64;

// unknownEventCount is exported for tests/diagnostics (SPA-020).
export let unknownEventCount = 0;

let refs = 0;
let running = false;
let controller: AbortController | null = null;
let lastEventId = '';
let attempt = 0;
let disconnectedAt = 0;
let retryTimer: ReturnType<typeof setTimeout> | null = null;

// ---- consumer refcounting (SPA-021/022) --------------------------------------

/** acquire registers a live-data consumer; the first one opens the stream. */
export function acquire(): void {
  refs++;
  if (refs === 1) start();
}

/** release drops a consumer; the last one closes the stream — no leak. */
export function release(): void {
  refs = Math.max(0, refs - 1);
  if (refs === 0) stop();
}

function start(): void {
  if (running) return;
  running = true;
  attempt = 0;
  disconnectedAt = 0;
  void connectLoop();
}

function stop(): void {
  running = false;
  if (retryTimer) {
    clearTimeout(retryTimer);
    retryTimer = null;
  }
  if (controller) {
    controller.abort();
    controller = null;
  }
  sseStatus.value = 'closed';
}

// ---- connection loop -----------------------------------------------------------

async function connectLoop(): Promise<void> {
  while (running) {
    // Time-based resume gap: too old to trust a partial resume (SPA-025).
    if (disconnectedAt && Date.now() - disconnectedAt > GAP_MS && lastEventId !== '') {
      await refetchAndReset('gap>120s');
    }
    sseStatus.value = 'connecting';
    controller = new AbortController();
    try {
      const headers: Record<string, string> = { Accept: 'text/event-stream' };
      if (lastEventId !== '') {
        // Resume from the last received event (SPA-024).
        headers['Last-Event-ID'] = lastEventId;
      }
      const resp = await fetch('/v1/fleet/events', {
        headers,
        credentials: 'include',
        signal: controller.signal,
        cache: 'no-store',
      });
      if (!resp.ok || !resp.body) {
        throw new Error('sse http ' + resp.status);
      }
      sseStatus.value = 'live';
      attempt = 0;
      markOnline();
      const outcome = await readStream(resp.body);
      if (outcome === 'gap-reopen') {
        // Deliberate fresh re-open after the gap refetch — not a failure, so
        // no offline flag and no backoff wait.
        disconnectedAt = 0;
        continue;
      }
      // Server closed the stream (drain/shutdown) — treat like a drop.
      throw new Error('sse stream ended');
    } catch (e) {
      if (!running) return; // deliberate close — not an error
      if (disconnectedAt === 0) disconnectedAt = Date.now();
      markOffline();
      const delay = backoffDelay(attempt);
      attempt++;
      retryDelayMs.value = delay;
      sseStatus.value = 'retrying';
      await sleep(delay);
      if (!running) return;
    }
  }
}

/** backoffDelay computes min(1s·2^n, 30s) ±25% jitter (SPA-023). */
export function backoffDelay(n: number): number {
  const base = Math.min(BACKOFF_INITIAL_MS * Math.pow(BACKOFF_FACTOR, n), BACKOFF_MAX_MS);
  const jitter = 1 - BACKOFF_JITTER + Math.random() * 2 * BACKOFF_JITTER;
  return Math.round(base * jitter);
}

function sleep(ms: number): Promise<void> {
  return new Promise((resolve) => {
    retryTimer = setTimeout(resolve, ms);
  });
}

async function refetchAndReset(why: string): Promise<void> {
  console.warn('sse: resume gap too large (' + why + ') — full fleet refetch');
  lastEventId = '';
  clearQueue();
  try {
    const res = await getFleet(); // full refetch, no ETag: we WANT a body
    if (res.page) applyFleetSnapshot(res.page);
  } catch {
    // still offline — the backoff loop keeps retrying
  }
}

// ---- SSE frame parsing -----------------------------------------------------------

async function readStream(body: ReadableStream<Uint8Array>): Promise<'ended' | 'gap-reopen'> {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let buf = '';
  let firstEvent = true;
  for (;;) {
    const { done, value } = await reader.read();
    if (done) return 'ended';
    buf += decoder.decode(value, { stream: true });
    let idx: number;
    // Frames are separated by a blank line.
    while ((idx = buf.indexOf('\n\n')) >= 0) {
      const frame = buf.slice(0, idx);
      buf = buf.slice(idx + 2);
      const ev = parseFrame(frame);
      if (ev === null) continue; // comment/keepalive
      if (firstEvent) {
        firstEvent = false;
        if (await checkResumeGap(ev.id)) {
          // Oversized event gap (SPA-025): the partial resume was discarded and
          // the fleet refetched; abort this stream and re-open a fresh one.
          controller?.abort();
          return 'gap-reopen';
        }
      }
      if (ev.id !== '') lastEventId = ev.id;
      dispatch(ev.event, ev.data);
    }
  }
}

interface SSEEvent {
  id: string;
  event: string;
  data: string;
}

function parseFrame(frame: string): SSEEvent | null {
  let id = '';
  let event = 'message';
  const data: string[] = [];
  let sawField = false;
  for (const line of frame.split('\n')) {
    if (line === '' || line.startsWith(':')) continue; // comment/keepalive
    sawField = true;
    const colon = line.indexOf(':');
    const field = colon < 0 ? line : line.slice(0, colon);
    let value = colon < 0 ? '' : line.slice(colon + 1);
    if (value.startsWith(' ')) value = value.slice(1);
    switch (field) {
      case 'id':
        id = value;
        break;
      case 'event':
        event = value;
        break;
      case 'data':
        data.push(value);
        break;
      // 'retry' is server-suggested; our schedule is contract-fixed (SPA-023).
    }
  }
  if (!sawField) return null;
  return { id, event, data: data.join('\n') };
}

/** checkResumeGap detects an id jump beyond GAP_EVENTS on the first event after
 * a reconnect; a too-large gap triggers the full-refetch path (SPA-025). */
async function checkResumeGap(firstId: string): Promise<boolean> {
  if (lastEventId === '' || firstId === '') return false;
  const last = Number(lastEventId);
  const first = Number(firstId);
  if (!Number.isFinite(last) || !Number.isFinite(first)) return false;
  const missed = first - last - 1;
  if (missed > GAP_EVENTS) {
    await refetchAndReset(`missed ${missed} events`);
    return true;
  }
  return false;
}

// ---- demultiplexing (one stream, many topics) ------------------------------------

type Handler = (data: unknown) => void;

const handlers: Record<string, Handler> = {
  'fleet-tile': (d) => {
    // Contract shape {dev_id, patch} (flat tolerated) → ONE flat patch that
    // coalesces per dev and writes ONE Signal<DevState> (VAL-FLEET-010).
    const flat = normalizeTilePatch(d);
    if (flat) enqueuePatch(flat);
  },
  'dev-revoked': (d) => {
    // The tile flips to its greyed+locked revoked state and STAYS visible
    // (VAL-FLEET-011); the aggregate correction rides the server's
    // fleet-summary broadcast.
    const id = (d as { dev_id?: string })?.dev_id;
    if (id) markDevRevoked(id);
  },
  'fleet-summary': (d) => {
    // Server-computed summary rendered VERBATIM — never recomputed here
    // (RES-3b, VAL-FLEET-005).
    if (d && typeof d === 'object' && 'aggregate_multiplier' in (d as object)) {
      applyFleetSummary(d as FleetSummary);
    }
  },
  freeze: (d) => {
    // The `freeze` event carries {active,ttl_s,reason}. Respect the active flag
    // so an active:false event lifts the freeze; default to active for a
    // payload-less legacy freeze. setFreeze persists the last-known state
    // (offline resilience) and flips the banner + deploy gating in EVERY open
    // session (VAL-DEPLOY-012/013).
    const active =
      d && typeof d === 'object' && 'active' in (d as object)
        ? Boolean((d as { active?: unknown }).active)
        : true;
    setFreeze(active, d);
  },
  rollout: (d) => {
    // Staged-rollout progress: `rollout{assignment_id,pct}` advances the
    // RolloutRail live (VAL-ROLLOUT-003); `rollout{halted:true,reason}` flips
    // the rail red with a freeze prompt (VAL-ROLLOUT-004). Folded per
    // assignment_id so exactly the rails watching that assignment re-render.
    applyRolloutEvent(d);
  },
  'assignment-changed': () => {
    // Assignment detail views are W-SPA-CONFIG's concern.
  },
  inbox: () => {
    // Admin inbox badge — consumed by the messaging views when they land.
  },
};

function dispatch(event: string, raw: string): void {
  const handler = handlers[event];
  if (!handler) {
    // Unknown topic: log + ignore — never throw, never touch the UI (SPA-020,
    // P20 append-only tolerance).
    unknownEventCount++;
    console.warn('sse: ignoring unknown event type:', event);
    return;
  }
  let data: unknown = null;
  if (raw !== '') {
    try {
      data = JSON.parse(raw);
    } catch {
      console.warn('sse: bad JSON payload for', event, '— ignored');
      return;
    }
  }
  try {
    handler(data);
    recordActivity(event, data);
  } catch (e) {
    console.warn('sse: handler failed for', event, e);
  }
}

// ---- live activity projection (home overview) ------------------------------------
// Projects the real demuxed topics into the home's rolling activity feed
// (store.liveEvents). High-volume fleet-tile patches are time-throttled so the
// feed reads as a human activity log, not a per-patch firehose. This is a pure
// read-side projection — it never touches the authoritative patch/coalescing path.
let lastTileActivity = 0;
const TILE_ACTIVITY_MS = 1500;

function recordActivity(event: string, data: unknown): void {
  const d = (data && typeof data === 'object' ? data : {}) as Record<string, unknown>;
  const dev = typeof d.dev_id === 'string' ? d.dev_id : '';
  switch (event) {
    case 'fleet-tile': {
      const now = Date.now();
      if (now - lastTileActivity < TILE_ACTIVITY_MS) return; // throttle the firehose
      lastTileActivity = now;
      const flat = normalizeTilePatch(d);
      const m =
        flat && typeof flat.multiplier_effective === 'number'
          ? ' → ×' + flat.multiplier_effective.toFixed(2)
          : '';
      pushLiveEvent('mult', 'TILE', `Metric update ${dev || 'device'}${m}`);
      break;
    }
    case 'dev-revoked':
      pushLiveEvent('revoke', 'REVOKE', `Device ${dev || '—'} revoked · cert rotated`);
      break;
    case 'fleet-summary': {
      const agg =
        typeof d.aggregate_multiplier === 'number'
          ? '×' + (d.aggregate_multiplier as number).toFixed(2)
          : '—';
      pushLiveEvent('mult', 'SUMMARY', `Fleet aggregate recomputed → ${agg}`);
      break;
    }
    case 'freeze':
      pushLiveEvent('alert', 'FREEZE', 'Fleet freeze kill-switch engaged');
      break;
    case 'rollout':
      pushLiveEvent('deploy', 'ROLLOUT', 'Config rollout progressing across the fleet');
      break;
    default:
      return; // unknown/handled-silently topics stay out of the feed
  }
}

// ---- bounded coalescing queue (SPA-026) -------------------------------------------

// pending is keep-latest-per-dev: a burst of patches for one dev collapses to
// the newest. Map iteration order = insertion order, so the first key is the
// oldest pending dev.
const pending = new Map<string, { dev_id: string }>();
let drainScheduled = false;

function enqueuePatch(patch: { dev_id: string }): void {
  if (pending.has(patch.dev_id)) {
    // keep-latest: replace in place (delete+set keeps it "newest").
    pending.delete(patch.dev_id);
  } else if (pending.size >= QUEUE_MAX) {
    // Saturated: drop the oldest-non-latest pending patch and flag it.
    const oldest = pending.keys().next().value;
    if (oldest !== undefined) pending.delete(oldest);
    coalescing.value = true;
  }
  pending.set(patch.dev_id, patch);
  scheduleDrain();
}

function scheduleDrain(): void {
  if (drainScheduled) return;
  drainScheduled = true;
  requestAnimationFrame(drain);
}

function drain(): void {
  drainScheduled = false;
  let n = 0;
  for (const [id, patch] of pending) {
    pending.delete(id);
    applyDevPatch(patch);
    if (++n >= DRAIN_PER_FRAME) break;
  }
  if (pending.size > 0) {
    scheduleDrain();
  } else if (coalescing.value) {
    coalescing.value = false;
  }
}

function clearQueue(): void {
  pending.clear();
  coalescing.value = false;
}

// ---- diagnostics ------------------------------------------------------------------

/** pendingQueueSize is exported for the bounded-queue evidence (SPA-026). */
export function pendingQueueSize(): number {
  return pending.size;
}

// Read-only diagnostics hook (browser-driven evidence for SPA-020/023/026):
// exposes queue depth, unknown-event count, and stream status. Reads only.
(globalThis as unknown as Record<string, unknown>).__tokSSE = {
  pending: () => pending.size,
  unknown: () => unknownEventCount,
  status: () => sseStatus.value,
  lastEventId: () => lastEventId,
};
