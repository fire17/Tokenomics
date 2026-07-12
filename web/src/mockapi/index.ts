// A THIN, typed mock of the near-term API surfaces the redesigned console needs but
// the backend does not serve yet: fleet spend timeseries, token timeseries by context
// section, anomaly points, and a budget-runway forecast. Just enough for the hero +
// the immediate next views — nothing speculative.
//
// HONESTY: every response carries a `preview: true` marker (PreviewMeta) so the UI can
// badge it "preview — not live data". Numbers are deterministic (a seeded PRNG) so the
// console renders stable across reloads, and the per-section token mix is grounded in
// defaultSections (web/src/econ/mock.ts), not invented. No network, no fonts, CSP-clean.

import { defaultSections, SECTION_IDS } from '../econ/mock.js';

// ---- preview marker (on EVERY response) ---------------------------------------

export interface PreviewMeta {
  /** Always true for mock data — the UI badges the surface as non-live. */
  preview: true;
  /** ISO timestamp the mock was generated (for a "as of" line). */
  generatedAt: string;
  /** Human note the UI can surface verbatim. */
  note: string;
}

const meta = (note: string, now: Date): PreviewMeta => ({
  preview: true,
  generatedAt: now.toISOString(),
  note,
});

// ---- deterministic PRNG (mulberry32) — stable renders, no Math.random ----------

function rng(seed: number): () => number {
  let a = seed >>> 0;
  return () => {
    a += 0x6d2b79f5;
    let t = a;
    t = Math.imul(t ^ (t >>> 15), t | 1);
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
  };
}

/** A fixed "today" keeps mock series reproducible; callers may override for tests. */
const DEFAULT_NOW = new Date('2026-07-12T00:00:00Z');

function daysBack(n: number, now: Date): Date[] {
  const out: Date[] = [];
  for (let i = n - 1; i >= 0; i--) {
    const d = new Date(now);
    d.setUTCDate(d.getUTCDate() - i);
    out.push(d);
  }
  return out;
}
const isoDay = (d: Date) => d.toISOString().slice(0, 10);

// ---- fleet spend timeseries ----------------------------------------------------

export interface SpendPoint {
  /** ISO date (YYYY-MM-DD). */
  t: string;
  /** Fleet spend that day, USD. */
  usd: number;
}
export interface FleetSpendSeries {
  meta: PreviewMeta;
  points: SpendPoint[];
  totalUsd: number;
}

/** Daily fleet spend over the last `days` days — a gentle weekly rhythm (weekdays
 *  heavier) around a ~$420/day baseline, deterministic. */
export function fleetSpendSeries(days = 30, now: Date = DEFAULT_NOW): FleetSpendSeries {
  const rand = rng(0xf1ee7);
  const points: SpendPoint[] = daysBack(days, now).map((d) => {
    const weekday = d.getUTCDay(); // 0 Sun .. 6 Sat
    const weekend = weekday === 0 || weekday === 6 ? 0.55 : 1.0;
    const jitter = 0.85 + rand() * 0.3;
    return { t: isoDay(d), usd: Math.round(420 * weekend * jitter * 100) / 100 };
  });
  const totalUsd = Math.round(points.reduce((a, p) => a + p.usd, 0) * 100) / 100;
  return { meta: meta('Fleet spend — preview (synthetic, not billed usage)', now), points, totalUsd };
}

// ---- token timeseries by context section --------------------------------------

export interface SectionTokenPoint {
  t: string;
  /** section id -> tokens that day. Keys are defaultSections ids. */
  bySection: Record<string, number>;
}
export interface TokenSectionSeries {
  meta: PreviewMeta;
  /** section ids in bar order (stable). */
  sections: string[];
  points: SectionTokenPoint[];
}

/** Daily token consumption split by context section, in the population-average
 *  proportions of defaultSections (so the stacked area matches the Platonic Bar). */
export function tokenSeriesBySection(days = 30, now: Date = DEFAULT_NOW): TokenSectionSeries {
  const rand = rng(0x70ce7);
  const sections = defaultSections.map((s) => s.id);
  const points: SectionTokenPoint[] = daysBack(days, now).map((d) => {
    const weekday = d.getUTCDay();
    const weekend = weekday === 0 || weekday === 6 ? 0.55 : 1.0;
    const dayTokens = 24_000_000 * weekend * (0.85 + rand() * 0.3); // ~24M tokens/day baseline
    const bySection: Record<string, number> = {};
    for (const s of defaultSections) {
      // section weight is a DOLLAR share; token volume skews toward cheap cache-read-
      // heavy sections, so approximate token mix by weight with a mild per-section tilt.
      const tilt = s.id === SECTION_IDS.toolcalls || s.id === SECTION_IDS.filereads ? 1.4 : 1.0;
      bySection[s.id] = Math.round(dayTokens * s.weight * tilt);
    }
    return { t: isoDay(d), bySection };
  });
  return { meta: meta('Token mix by context section — preview (synthetic)', now), sections, points };
}

// ---- anomaly points ------------------------------------------------------------

export interface AnomalyPoint {
  t: string;
  usd: number;
  /** Standard deviations above the baseline (why it flagged). */
  z: number;
  label: string;
}
export interface AnomalySeries {
  meta: PreviewMeta;
  points: AnomalyPoint[];
}

/** A couple of plausible spend anomalies for the hero's "attention" strip. */
export function anomalies(now: Date = DEFAULT_NOW): AnomalySeries {
  const days = daysBack(30, now);
  const points: AnomalyPoint[] = [
    { t: isoDay(days[11]), usd: 1180.4, z: 3.2, label: 'Agent-fleet burst — 3 accounts, uncompacted long runs' },
    { t: isoDay(days[23]), usd: 902.7, z: 2.4, label: 'Unpriced model rows spiked cost estimate' },
  ];
  return { meta: meta('Spend anomalies — preview (synthetic detector)', now), points };
}

// ---- budget-runway forecast ----------------------------------------------------

export interface BudgetRunway {
  meta: PreviewMeta;
  budgetUsd: number;
  spentUsd: number;
  dailyBurnUsd: number;
  daysRemaining: number;
  /** ISO date the budget is projected to exhaust at the current burn. */
  projectedExhaustion: string;
}

/** Straight-line runway from the trailing burn rate of `fleetSpendSeries`. */
export function budgetRunway(budgetUsd = 15_000, now: Date = DEFAULT_NOW): BudgetRunway {
  const series = fleetSpendSeries(30, now);
  const spentUsd = series.totalUsd;
  const dailyBurnUsd = Math.round((spentUsd / series.points.length) * 100) / 100;
  const remaining = Math.max(0, budgetUsd - spentUsd);
  const daysRemaining = dailyBurnUsd > 0 ? Math.round(remaining / dailyBurnUsd) : Infinity;
  const exhaust = new Date(now);
  exhaust.setUTCDate(exhaust.getUTCDate() + (Number.isFinite(daysRemaining) ? daysRemaining : 0));
  return {
    meta: meta('Budget runway — preview (straight-line from synthetic burn)', now),
    budgetUsd,
    spentUsd,
    dailyBurnUsd,
    daysRemaining,
    projectedExhaustion: isoDay(exhaust),
  };
}
