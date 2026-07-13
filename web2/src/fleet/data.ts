// Fleet hub data layer (FRONTEND-V2-DESIGN.md §2.5). The device roster is LIVE
// (GET /v1/fleet — the same paged list the v1 console reads), rendered verbatim
// with its server summary. Enrollment-funnel counts and team segments are DERIVED
// from that live data. The per-device usage TREND is now LIVE too (GET
// /v1/devs/{id}/usage/daily). Per-device chat and batch/QR enroll remain preview
// seams (pilled) until their routes wire.
import type { DevState, FleetSummary } from '../../../web/src/api.dtos.js';
import { apiGetPanel, type PanelState } from '../api.js';

export type { DevState, FleetSummary };
export type { PanelState };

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

// ---- LIVE: GET /v1/devs/{id}/usage/daily (internal/server/measured.go) ---------
//
// trendPreview() USED TO LIVE HERE and is DELETED — no fallback, no "keep it for the
// demo". It was a seeded linear-congruential generator (a = a*1664525 + 1013904223)
// hashed off the DEVICE ID, emitting 14 numbers in [40,100) that drew a confident,
// plausible, entirely invented usage curve — deterministic, so it even looked stable
// across reloads. A fabricating fallback is the failure mode, not the safety net:
// the states below (no consent / dropped series / nothing measured yet) are all
// TRUE things to say, and each of them beats a curve made of arithmetic.

/** One measured day for one device (server shape: measured.go dayPoint). */
export interface DevDayPoint {
  date: string;
  tokens: number;
  cost_usd: number;
  devs: number;
  /** Engine padding to keep the 14-day window stable — NOT a measured zero. */
  zero_filled?: boolean;
}

export interface DevDailyDTO {
  dev_id?: string;
  days?: DevDayPoint[];
  /** FALSE means the trend is NOT DERIVABLE — the device never consented to usage
   *  sharing. It does not mean zero. An engineer who did a full week of work and
   *  never granted the scope must never render as a flat line at the floor. */
  consented?: boolean;
  reports_synthetic_excluded?: number;
  /** The server's own words when it dropped something (e.g. a non-conforming series
   *  refused rather than coerced). Rendered verbatim as provenance. */
  note?: string;
}

export const DEV_DAILY_ROUTE = 'GET /v1/devs/{id}/usage/daily';

/** Fetch ONE device's measured daily series. Uses the shared panel seam so a 501
 *  stays an honest "landing" state instead of an invented curve. */
export function fetchDevDaily(devId: string, signal?: AbortSignal): Promise<PanelState<DevDailyDTO>> {
  return apiGetPanel<DevDailyDTO>(`/v1/devs/${encodeURIComponent(devId)}/usage/daily`, signal);
}
