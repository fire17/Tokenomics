// The shared v2 live channel (FRONTEND-V2-DESIGN.md §4 "live everywhere"). ONE
// SSE stream of /v1/fleet/events, reference-counted so any number of hubs (Fleet
// tiles, Pulse activity) consume it without opening duplicate streams. Events are
// REAL server topics — summarized honestly from their payloads, never fabricated;
// an unrecognized topic is simply not shown (forward-tolerant, mirrors v1 sse.ts).
//
// EventSource is same-origin so the session cookie rides automatically, and the
// stream stays within `connect-src 'self'` (strict CSP). It is a live *projection*,
// never a source of truth — the roster/summary GETs remain authoritative.
import { signal } from '@preact/signals';

export interface LiveEvent {
  seq: number;
  kind: string; // tile|revoke|summary|freeze|deploy|chat|…  (tone/topic key)
  tag: string;  // short uppercase gutter label
  msg: string;  // plain text derived from the server payload (activity-log data)
  at: number;   // epoch ms
}

export const liveEvents = signal<LiveEvent[]>([]);
export const liveConnected = signal(false);

// The named topics the fleet bus emits (mirrors v1 web/src/sse.ts handlers).
// THIS LIST IS THE WHOLE CONTRACT: addEventListener is bound per name below, so a
// server topic that is NOT listed here is INVISIBLE to the SPA — it is never received,
// not merely unstyled. Any new server-side topic MUST be added here (and given a
// summarize() case) or it silently does nothing. 'notification' is listed ahead of its
// emitter (W-NOTIF, GET /v1/notifications still 501): listening for a topic nobody
// emits yet is inert, so the listener can land before the server side does.
const TOPICS = ['fleet-tile', 'dev-revoked', 'fleet-summary', 'freeze', 'rollout', 'assignment-changed', 'inbox', 'chat', 'notification'];

const MAX = 40;
let es: EventSource | null = null;
let refs = 0;
let seq = 0;

function summarize(name: string, d: Record<string, unknown> | null): { kind: string; tag: string; msg: string } {
  const dev = (d?.dev_id as string) || (d?.dev as string) || '';
  switch (name) {
    case 'fleet-tile': return { kind: 'tile', tag: 'TILE', msg: dev ? `device ${dev} updated` : 'device updated' };
    case 'dev-revoked': return { kind: 'revoke', tag: 'REVOKE', msg: dev ? `device ${dev} revoked` : 'device revoked' };
    case 'fleet-summary': return { kind: 'summary', tag: 'FLEET', msg: 'fleet summary updated' };
    case 'freeze': return { kind: 'freeze', tag: 'FREEZE', msg: d?.active === false ? 'fleet freeze lifted' : 'fleet frozen' };
    case 'rollout': return d?.halted
      ? { kind: 'alert', tag: 'HALT', msg: `rollout halted: ${(d?.reason as string) || 'unspecified'}` }
      : { kind: 'deploy', tag: 'DEPLOY', msg: `rollout ${(d?.assignment_id as string) || ''} ${d?.pct ?? ''}%`.trim() };
    case 'chat': return { kind: 'chat', tag: 'CHAT', msg: dev ? `message from ${dev}` : 'device message' };
    case 'assignment-changed': return { kind: 'deploy', tag: 'ASSIGN', msg: dev ? `assignment changed for ${dev}` : 'assignment changed' };
    case 'inbox': return { kind: 'chat', tag: 'INBOX', msg: dev ? `inbox activity from ${dev}` : 'inbox activity' };
    case 'notification': return { kind: 'alert', tag: 'NOTIFY', msg: (d?.title as string) || (d?.message as string) || 'notification' };
    // Forward-tolerant: an unrecognized topic is summarized generically, never dropped
    // and never fabricated (mirrors v1 sse.ts).
    default: return { kind: name, tag: name.slice(0, 6).toUpperCase(), msg: `${name} event` };
  }
}

function push(name: string, raw: string): void {
  let d: Record<string, unknown> | null = null;
  if (raw) {
    try {
      d = JSON.parse(raw) as Record<string, unknown>;
    } catch {
      return; // bad JSON — ignore, never render garbage
    }
  }
  const s = summarize(name, d);
  seq += 1;
  const next = [{ seq, kind: s.kind, tag: s.tag, msg: s.msg, at: Date.now() }, ...liveEvents.value];
  if (next.length > MAX) next.length = MAX;
  liveEvents.value = next;
}

/** Open (or join) the shared stream. Returns an unsubscribe that closes the
 *  stream when the last consumer leaves. Safe when EventSource is unavailable. */
export function subscribeLive(): () => void {
  refs += 1;
  if (!es && typeof EventSource !== 'undefined') {
    try {
      es = new EventSource('/v1/fleet/events');
      es.onopen = () => { liveConnected.value = true; };
      es.onerror = () => { liveConnected.value = false; };
      for (const topic of TOPICS) {
        es.addEventListener(topic, (e) => push(topic, (e as MessageEvent).data));
      }
    } catch {
      es = null;
    }
  }
  return () => {
    refs -= 1;
    if (refs <= 0) {
      refs = 0;
      es?.close();
      es = null;
      liveConnected.value = false;
    }
  };
}
