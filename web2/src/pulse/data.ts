// Pulse data layer: the ONE live wire (fleet usage timeseries) plus the preview
// sources for surfaces the backend does not serve to v2 yet. Live figures are
// rendered verbatim with a coverage stamp; preview figures wear a PreviewPill.
import { anomalies, budgetRunway, type AnomalyPoint, type BudgetRunway } from '../../../web/src/mockapi/index.js';
import { catalogMethods, previewEffective } from '../../../web/src/econ/mock.js';

// ---- LIVE: GET /v1/fleet/usage/timeseries (internal/server/timeseries.go) -------

interface TsBucket {
  bucket_start: string;
  total_tokens: number;
}
interface TsCoverage {
  status: string;
  since?: string;
}
interface TimeseriesResp {
  series: TsBucket[];
  coverage: TsCoverage;
  total: number;
}

/** The honest render states for the live spend series — a fetch error, an empty
 *  (but genuine) series, and a populated one are all DISTINCT, never collapsed
 *  into a fabricated line or a false-empty (honesty creed). */
export type SpendState =
  | { kind: 'loading' }
  | { kind: 'error'; status: number }
  | { kind: 'empty'; coverage: TsCoverage }
  | { kind: 'ok'; points: number[]; labels: string[]; total: number; coverage: TsCoverage };

/** Fetch the live fleet token series (daily buckets). Verbatim server data — no
 *  client recompute. Distinguishes 401/error from a real empty series. */
export async function fetchSpend(signal?: AbortSignal): Promise<SpendState> {
  let res: Response;
  try {
    res = await fetch('/v1/fleet/usage/timeseries?bucket=day', {
      credentials: 'same-origin',
      headers: { accept: 'application/json' },
      signal,
    });
  } catch (e) {
    if ((e as { name?: string }).name === 'AbortError') throw e;
    return { kind: 'error', status: 0 };
  }
  if (!res.ok) return { kind: 'error', status: res.status };
  const j = (await res.json()) as TimeseriesResp;
  const series = j.series ?? [];
  if (series.length === 0) return { kind: 'empty', coverage: j.coverage ?? { status: 'partial' } };
  return {
    kind: 'ok',
    points: series.map((b) => b.total_tokens),
    labels: series.map((b) => b.bucket_start),
    total: j.total ?? series.length,
    coverage: j.coverage ?? { status: 'complete' },
  };
}

// ---- PREVIEW: burn-vs-budget + anomalies (web/src/mockapi) ----------------------

export function burn(): BudgetRunway {
  return budgetRunway();
}
export function anomalyRail(): AnomalyPoint[] {
  return anomalies().points;
}

// ---- PREVIEW: Next-Best-Action, derived honestly from the catalog ---------------
// The demo posture Pulse projects (store.ts) already applies these — NBA is the
// strongest rec NOT yet in that posture, so it is a genuine "do this next".
const APPLIED = new Set(['semble', 'cship', 'ponytail']);

export interface Nba {
  id: string;
  label: string;
  effective: number;
}
export function nextBestAction(): Nba {
  let best: Nba | null = null;
  for (const m of catalogMethods) {
    if (APPLIED.has(m.id)) continue;
    const eff = previewEffective(m.id);
    if (!best || eff > best.effective) best = { id: m.id, label: m.label, effective: eff };
  }
  // Catalog is never empty, but stay total.
  return best ?? { id: '', label: '', effective: 1 };
}

// ---- PREVIEW: recent fleet activity ---------------------------------------------
// Mirrors the v1 LiveEvent shape (web/src/store.tsx) so wiring the shared SSE
// channel later (W1/live) is a drop-in swap — see wired.ts 'pulse.activity'.
export interface ActivityEvent {
  seq: number;
  kind: string; // deploy|approve|drift|revoke|mult|alert|freeze|enroll
  tag: string;
  msg: string;
  at: number;
}

/** A small deterministic recent-activity list for the preview feed. Not live. */
export function recentActivity(now: number = Date.parse('2026-07-12T09:00:00Z')): ActivityEvent[] {
  const mins = (m: number) => now - m * 60_000;
  const rows: Array<[string, string, string, number]> = [
    ['enroll', 'ENROLL', 'mac-studio-07 enrolled (usage-consent on)', mins(4)],
    ['deploy', 'DEPLOY', 'v0.1.28 ring-1 → 12 devices converged', mins(19)],
    ['approve', 'APPROVE', 'org-default config change co-signed (four-eyes)', mins(52)],
    ['mult', 'MULT', 'fleet multiplier ticked ×1.31 → ×1.34', mins(88)],
    ['alert', 'ALERT', 'apply-error spike on 2 devices — auto-annotated', mins(140)],
  ];
  return rows.map(([kind, tag, msg, at], i) => ({ seq: rows.length - i, kind, tag, msg, at }));
}
