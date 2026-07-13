// Fleet hub data layer (FRONTEND-V2-DESIGN.md §2.5). The device roster is LIVE
// (GET /v1/fleet — the same paged list the v1 console reads), rendered verbatim
// with its server summary. Enrollment-funnel counts and team segments are DERIVED
// from that live data. Per-device trend/compliance/chat and batch/QR enroll are
// preview seams (pilled) until their routes wire.
import type { DevState, FleetSummary } from '../../../web/src/api.dtos.js';

export type { DevState, FleetSummary };

interface FleetPage {
  devs: DevState[];
  next?: string;
  etag: string;
  generated_at: string;
  summary?: FleetSummary;
}

/** Distinct, honest render states for the live roster — a fetch error, a genuinely
 *  empty fleet, and a populated one are never collapsed. */
export type FleetState =
  | { kind: 'loading' }
  | { kind: 'error'; status: number }
  | { kind: 'empty' }
  | { kind: 'ok'; devs: DevState[]; summary?: FleetSummary; minted?: number; generatedAt: string };

async function getJSON<T>(path: string, signal?: AbortSignal): Promise<T | { __status: number }> {
  const res = await fetch(path, { credentials: 'same-origin', headers: { accept: 'application/json' }, signal });
  if (!res.ok) return { __status: res.status };
  return (await res.json()) as T;
}

/** Fetch the live fleet roster (first page). Best-effort folds in the count of
 *  outstanding enrollment tokens for the funnel's "minted" stage. */
export async function fetchFleet(signal?: AbortSignal): Promise<FleetState> {
  let page: FleetPage | { __status: number };
  try {
    page = await getJSON<FleetPage>('/v1/fleet?limit=100', signal);
  } catch (e) {
    if ((e as { name?: string }).name === 'AbortError') throw e;
    return { kind: 'error', status: 0 };
  }
  if ('__status' in page) return { kind: 'error', status: page.__status };
  const devs = page.devs ?? [];
  if (devs.length === 0) return { kind: 'empty' };

  let minted: number | undefined;
  try {
    const toks = await getJSON<{ tokens?: unknown[] }>('/v1/enroll/tokens', signal);
    if (!('__status' in toks)) minted = toks.tokens?.length ?? 0;
  } catch {
    /* token count is optional context — the roster is the live figure */
  }
  return { kind: 'ok', devs, summary: page.summary, minted, generatedAt: page.generated_at };
}

// ---- derivations over the live roster --------------------------------------

export interface FunnelStage {
  key: string;
  count: number | null; // null = not derivable (rendered "—", never faked)
}

/** minted → enrolled → reporting → converged, derived from the live summary +
 *  token count. `enrolled` is the actual roster size (devs.length) — NOT
 *  summary.aggregate_devs, which counts only the narrower subset of devices
 *  that contribute to the aggregate multiplier (active + consent-granted +
 *  priced); using that field as "enrolled" undercounts and can read as fewer
 *  enrolled than reporting. A stage with no source figure is null, never a
 *  fabricated number. */
export function funnel(summary: FleetSummary | undefined, minted: number | undefined, totalDevs: number): FunnelStage[] {
  return [
    { key: 'minted', count: minted ?? null },
    { key: 'enrolled', count: totalDevs },
    { key: 'reporting', count: summary?.online ?? null },
    { key: 'converged', count: summary?.on_latest ?? null },
  ];
}

export interface Segment {
  team: string;
  count: number;
}

/** Team segments from the live roster (device.team_id). Unlabeled devices fall
 *  into an "unassigned" bucket. Sorted largest-first. */
export function teamSegments(devs: DevState[]): Segment[] {
  const by = new Map<string, number>();
  for (const d of devs) {
    const k = d.team_id || 'unassigned';
    by.set(k, (by.get(k) ?? 0) + 1);
  }
  return [...by.entries()].map(([team, count]) => ({ team, count })).sort((a, b) => b.count - a.count);
}

/** The status tone a heatboard tile / row badge uses (semantic triad). */
export function statusTone(d: DevState): 'ok' | 'warn' | 'bad' {
  if (d.status === 'revoked' || d.status === 'deprovisioned') return 'bad';
  if (isStale(d)) return 'warn';
  return 'ok';
}

const STALE_MS = 24 * 60 * 60 * 1000;
export function isStale(d: DevState): boolean {
  if (!d.last_seen) return false;
  const t = Date.parse(d.last_seen);
  return Number.isFinite(t) && Date.now() - t > STALE_MS;
}

/** A small deterministic per-device usage trend for the drawer sparkline —
 *  PREVIEW (seeded on the dev id), never a claimed per-device series. */
export function trendPreview(devId: string): number[] {
  let a = 0;
  for (let i = 0; i < devId.length; i++) a = (a * 31 + devId.charCodeAt(i)) >>> 0;
  const out: number[] = [];
  for (let i = 0; i < 14; i++) {
    a = (a * 1664525 + 1013904223) >>> 0;
    out.push(40 + (a % 60));
  }
  return out;
}
