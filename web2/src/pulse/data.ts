// Pulse data layer: the LIVE wires (fleet usage timeseries + the anomaly rail) plus
// the preview sources for surfaces the backend does not serve to v2 yet. Live figures
// are rendered verbatim with a coverage stamp; preview figures wear a PreviewPill.
import { budgetRunway, type BudgetRunway } from '../../../web/src/mockapi/index.js';
import { catalogMethods, previewEffective } from '../../../web/src/econ/mock.js';
import { apiGetPanel, type PanelState } from '../api.js';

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

// ---- LIVE: GET /v1/fleet/anomalies (internal/server/anomaly.go) ------------------
//
// AN ANOMALY IS AN ACCUSATION: a flagged day sends someone to interrogate an engineer
// about a spike. So the server states its BASELINE (the statistic, the median, the
// dispersion and its kind, the flag line, the sample size) and the rail renders that
// baseline beside the z-scores — a z-score whose baseline the reader cannot see is a
// number they cannot argue with.
//
// The rail NEVER collapses "no rows" into "all clear". The server distinguishes four
// no-row worlds and so does anomalyVerdict(): nothing measured · a sample too thin for
// a median/MAD baseline · a sample with zero spread (nothing is judgeable) · and the
// single honest all-clear (a real baseline, a real sample, no day cleared the bar).
export const ANOMALIES_ROUTE = 'GET /v1/fleet/anomalies';

/** One flagged day. `label` is the server's own derivation (spend, multiple of the
 *  median, statistic, sample size, devices that contributed) — rendered verbatim. */
export interface AnomalyPoint {
  t: string;
  usd: number;
  z: number;
  label: string;
}

/** The STATED statistic behind every z above. dispersion_kind is "mad", the
 *  "mean_abs_dev" fallback (the MAD was exactly zero), or "none" — no spread at all,
 *  in which case NOTHING is flaggable and nothing was flagged. */
export interface AnomalyBaseline {
  statistic: string;
  dispersion_kind: string;
  median_usd: number;
  dispersion_usd: number;
  sigma_usd: number;
  threshold_z: number;
  direction: string;
  days_considered: number;
  min_days_required: number;
  zero_filled_days_excluded: number;
  window_from?: string;
  window_to?: string;
}

/** What the sample is made of — and what it is missing. */
export interface AnomalyCoverage {
  devs_total: number;
  devs_consented: number;
  devs_with_series: number;
  devs_malformed: number;
  reports_synthetic_excluded: number;
}

export interface AnomaliesDTO {
  points?: AnomalyPoint[];
  baseline?: AnomalyBaseline;
  coverage?: AnomalyCoverage;
  sample_empty?: boolean;
  /** The server's own account of WHY there are no rows (empty / thin / no-dispersion /
   *  a genuine all-clear). Server-authored derivation text — rendered verbatim, never
   *  paraphrased into a cheerier sentence. */
  note?: string;
  as_of?: string;
}

export function fetchAnomalies(signal?: AbortSignal): Promise<PanelState<AnomaliesDTO>> {
  return apiGetPanel<AnomaliesDTO>('/v1/fleet/anomalies', signal);
}

/** Why the rail shows what it shows. 'clear' is the ONLY all-clear — every other
 *  no-row verdict means the data could not judge, which is not the same as innocence. */
export type AnomalyVerdict = 'flagged' | 'empty-sample' | 'thin-sample' | 'no-dispersion' | 'clear';

export function anomalyVerdict(d: AnomaliesDTO): AnomalyVerdict {
  const pts = d.points ?? [];
  if (pts.length > 0) return 'flagged';
  const b = d.baseline;
  if (d.sample_empty || !b || b.days_considered === 0) return 'empty-sample';
  if (b.days_considered < b.min_days_required) return 'thin-sample';
  if (b.dispersion_kind === 'none' || b.sigma_usd <= 0) return 'no-dispersion';
  return 'clear';
}

/** The median/dispersion figures only EXIST once the server actually computed a
 *  baseline (measured days ≥ the minimum). Below that they are the zero-values of an
 *  uncomputed struct — rendering them as "median $0.00" would invent a measurement. */
export function baselineComputed(b: AnomalyBaseline | undefined): boolean {
  return !!b && b.days_considered >= b.min_days_required;
}

// ---- PREVIEW: burn-vs-budget (web/src/mockapi) -----------------------------------

export function burn(): BudgetRunway {
  return budgetRunway();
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

// ---- Fleet activity: SSE ONLY, never fabricated ----------------------------------
// There is deliberately NO mock activity feed here. The activity panels read the
// shared live channel (web2/src/live.ts -> GET /v1/fleet/events) and render an
// honest empty state when it is silent.
//
// A hardcoded fixture feed used to live here and was rendered as a FALLBACK
// whenever SSE was down. That was a latent lie: PreviewPill returns null the moment
// wired.tsx flips 'pulse.activity' to 'live' (wired.tsx:72), so the flip alone would
// have promoted five invented rows (fake enrolments, deploys, multiplier ticks) to
// unmarked fact. Deleted, not pilled — the honesty creed (ADR-E1): an empty channel
// says nothing, it does not invent. Do NOT reintroduce a fallback feed; seed the
// panel from GET /v1/activity (W-NOTIF) once that handler stops returning 501.
// A guard test in cmd/tokenomicsd/w2v2_guard_test.go fails if a fixture comes back.
