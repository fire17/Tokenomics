// Spend hub data layer (FRONTEND-V2-DESIGN.md §2.2). TWO surfaces are LIVE: the
// tokens/day series (reuses the Pulse timeseries client — one wire, no second copy)
// and the MEASURED dollars/day series + coverage ledger (GET /v1/fleet/usage/daily,
// internal/server/measured.go). By-section, Pareto and unit economics are still
// PREVIEW (mock) and stay pilled. The time-machine windows all of it client-side.
import { fleetSpendSeries, tokenSeriesBySection } from '../../../web/src/mockapi/index.js';
import { defaultSections } from '../../../web/src/econ/mock.js';
import { apiGetPanel, type PanelState } from '../api.js';

export { fetchSpend, type SpendState } from '../pulse/data.js';
export type { PanelState };

export const SECTIONS = defaultSections;
const HUE = (i: number) => `var(--sec-${(i % 6) + 1})`;

// The mock timelines (30 days) — always present, so the time-machine is always
// demoable even before the live fleet reports usage.
export const spend = fleetSpendSeries(30);       // { points:[{t,usd}], totalUsd }
export const sectionTokens = tokenSeriesBySection(30); // { sections, points:[{t,bySection}] }

/** ISO day labels for the shared timeline. */
export const dayLabels = spend.points.map((p) => p.t);
export const DAYS = dayLabels.length;

const clampWin = (i0: number, i1: number): [number, number] => {
  const a = Math.max(0, Math.min(i0, i1));
  const b = Math.min(DAYS - 1, Math.max(i0, i1));
  return [a, b];
};

/** Windowed section token totals → normalized weights (Σ=1). Drives the chrome
 *  spine re-flow (store.spineMix) and the stacked view. */
export function windowMix(i0: number, i1: number): Record<string, number> {
  const [a, b] = clampWin(i0, i1);
  const totals: Record<string, number> = {};
  let grand = 0;
  for (const s of SECTIONS) totals[s.id] = 0;
  for (let i = a; i <= b; i++) {
    const bySection = sectionTokens.points[i].bySection;
    for (const s of SECTIONS) {
      totals[s.id] += bySection[s.id] ?? 0;
      grand += bySection[s.id] ?? 0;
    }
  }
  const mix: Record<string, number> = {};
  for (const s of SECTIONS) mix[s.id] = grand > 0 ? totals[s.id] / grand : s.weight;
  return mix;
}

/** Windowed tokens-by-section, as StackedBars groups (one group per day). */
export function windowStacks(i0: number, i1: number) {
  const [a, b] = clampWin(i0, i1);
  const groups = [];
  for (let i = a; i <= b; i++) {
    const bySection = sectionTokens.points[i].bySection;
    groups.push({
      label: dayLabels[i].slice(5), // MM-DD
      segments: SECTIONS.map((s, idx) => ({
        label: s.label,
        value: bySection[s.id] ?? 0,
        color: HUE(idx),
      })),
    });
  }
  return groups;
}

/** Windowed avoidable-spend Pareto: each section's dollar share over the window
 *  (token share × window spend) — the biggest avoidable slices first. */
export function windowPareto(i0: number, i1: number) {
  const [a, b] = clampWin(i0, i1);
  const mix = windowMix(a, b);
  let usd = 0;
  for (let i = a; i <= b; i++) usd += spend.points[i].usd;
  return SECTIONS.map((s) => ({ label: s.label, value: Math.round(mix[s.id] * usd * 100) / 100 }));
}

export interface UnitEcon {
  spendUsd: number;
  tokens: number;
  perMillion: number;   // $/1M tokens
  perSession: number;   // $/session (assumed sessions/day)
  perActiveDay: number; // $/active-day
  days: number;
}

const ASSUMED_SESSIONS_PER_DAY = 9; // preview assumption, surfaced in the caption

/** Windowed unit economics — $/1M tokens is a real ratio of the window's mock
 *  spend to its mock tokens; $/session and $/active-day carry the sessions/day
 *  assumption (labeled). All PREVIEW until the live cost+session feed wires. */
export function windowUnitEcon(i0: number, i1: number): UnitEcon {
  const [a, b] = clampWin(i0, i1);
  let usd = 0;
  let tokens = 0;
  for (let i = a; i <= b; i++) {
    usd += spend.points[i].usd;
    const bySection = sectionTokens.points[i].bySection;
    for (const s of SECTIONS) tokens += bySection[s.id] ?? 0;
  }
  const days = b - a + 1;
  return {
    spendUsd: Math.round(usd * 100) / 100,
    tokens,
    perMillion: tokens > 0 ? Math.round((usd / (tokens / 1_000_000)) * 100) / 100 : 0,
    perActiveDay: days > 0 ? Math.round((usd / days) * 100) / 100 : 0,
    perSession: days > 0 ? Math.round((usd / (days * ASSUMED_SESSIONS_PER_DAY)) * 100) / 100 : 0,
    days,
  };
}

// ---- LIVE: GET /v1/fleet/usage/daily (internal/server/measured.go) -------------
//
// windowSpendLine() USED TO LIVE HERE and is DELETED. It drew mock dollars with a
// ±28% "cohort p25–p75 band" (usd × 0.72 … usd × 1.28) — a confidence interval
// nobody measured, computed from the very number it claimed to bracket. A band is a
// claim about the SPREAD of a population; that one only ever said "×0.72/×1.28". The
// real route serves measured dollars with an explicit coverage ledger instead: what
// the sample IS, and what it is missing. Shapes below are read from the handler
// (measured.go dayPoint / dailyCoverage), not guessed.

/** One calendar day of the org series, verbatim from the server. */
export interface DayPoint {
  date: string;
  tokens: number;
  cost_usd: number;
  devs: number;
  /** The engine PADDED this day to keep the window stable. It is a member of the
   *  series but NOT a measured $0 — renders as a gap, never as a zero bar. */
  zero_filled?: boolean;
}

/** The honesty ledger the response carries: a figure whose sample you cannot see is
 *  a figure you cannot judge. */
export interface DailyCoverage {
  devs_total: number;
  devs_consented: number;
  devs_with_series: number;
  devs_malformed: number;
  reports_synthetic_excluded: number;
}

export interface FleetDailyDTO {
  days?: DayPoint[];
  coverage?: DailyCoverage;
}

export const FLEET_DAILY_ROUTE = 'GET /v1/fleet/usage/daily';

/** Fetch the measured org per-day series. Uses the shared panel seam, so a 501 stays
 *  a first-class "landing" state and never a fabricated line. */
export function fetchFleetDaily(signal?: AbortSignal): Promise<PanelState<FleetDailyDTO>> {
  return apiGetPanel<FleetDailyDTO>('/v1/fleet/usage/daily', signal);
}

/** The measured days that fall inside the scrubber's window [from,to] (ISO days,
 *  inclusive). The window is a DATE range, not an index range: the time machine's
 *  timeline and the server's measured window are different spans, and mapping one
 *  onto the other by index would silently relabel measured days. Days outside the
 *  window are not dropped quietly — the panel counts and discloses them. */
export function daysInWindow(days: DayPoint[], from: string, to: string): DayPoint[] {
  return days.filter((d) => d.date >= from && d.date <= to);
}
