// Rollout view-model (VAL-ROLLOUT-002/003/004/005) — pure, DOM-free logic so it
// is node-verifiable (web/test/rollout_check.ts) and the view stays a thin
// renderer.
//
// The cardinal rule (T3-ADR-8, VAL-ROLLOUT-002): render whatever progression
// field the spine ships — `waves` OR `rings` — by READING the field, never
// hardcoding a "ring"/"wave" label. parseProgression is agnostic: it detects
// whichever key the spine finalizes and carries the kind through as data, so
// the same code renders both shapes correctly.

import type { VersionBucket } from './api.js';

// ---- staged progression (waves | rings), read not assumed -------------------

export interface Stage {
  // The stage's own label as the spine ships it (e.g. "wave 1", "canary ring").
  label: string;
  // Optional per-stage rollout percentage / device count, when present.
  pct?: number;
  count?: number;
}

export interface Progression {
  // `kind` is the field NAME the spine used ("waves" or "rings" or any future
  // value) — carried as data, never compared against a hardcoded constant to
  // decide rendering. The view shows it verbatim as the progression label.
  kind: string;
  stages: Stage[];
}

// Field names that carry a staged progression array. Order does not imply a
// preference — the FIRST present key wins, whichever the spine finalized. New
// spine vocabularies only need an entry here; the renderer never changes.
const PROGRESSION_KEYS = ['waves', 'rings', 'stages', 'phases'];

/** parseProgression reads whichever progression field the spine ships and
 * returns a uniform {kind, stages}. It never assumes "wave" vs "ring": the
 * present field name becomes `kind`, carried through as data (VAL-ROLLOUT-002).
 * Returns null when no recognized progression field is present. */
export function parseProgression(raw: unknown): Progression | null {
  if (!raw || typeof raw !== 'object') return null;
  const obj = raw as Record<string, unknown>;
  // Explicit {kind, stages} shape passes through directly.
  if (typeof obj.kind === 'string' && Array.isArray(obj.stages)) {
    return { kind: obj.kind, stages: (obj.stages as unknown[]).map(coerceStage) };
  }
  for (const key of PROGRESSION_KEYS) {
    const val = obj[key];
    if (Array.isArray(val)) {
      return { kind: key, stages: val.map(coerceStage) };
    }
  }
  return null;
}

function coerceStage(s: unknown, i: number): Stage {
  if (s && typeof s === 'object') {
    const o = s as Record<string, unknown>;
    const label =
      typeof o.label === 'string'
        ? o.label
        : typeof o.name === 'string'
          ? (o.name as string)
          : `stage ${i + 1}`;
    const pct = typeof o.pct === 'number' ? o.pct : undefined;
    const count = typeof o.count === 'number' ? o.count : undefined;
    return { label, pct, count };
  }
  if (typeof s === 'string') return { label: s };
  return { label: `stage ${i + 1}` };
}

// ---- live rail state (VAL-ROLLOUT-003/004) ----------------------------------

export interface RolloutState {
  assignment_id: string;
  // Clamped 0..100 fill percentage — advances live from `rollout{pct}` events.
  pct: number;
  // True once a `rollout{halted:true}` event arrives (auto-halt on failure-%).
  halted: boolean;
  // The halt reason, shown next to the red rail (empty when not halted).
  reason: string;
}

/** rolloutFromEvent folds a `rollout` SSE payload into a RolloutState. A payload
 * with `halted:true` sets the halted flag + reason (rail turns red); pct is
 * clamped to 0..100 so a malformed value never overflows the rail. `prev` lets
 * a halt event that omits pct preserve the last known fill. Returns null when
 * the payload has no assignment_id. */
export function rolloutFromEvent(raw: unknown, prev?: RolloutState): RolloutState | null {
  if (!raw || typeof raw !== 'object') return null;
  const o = raw as Record<string, unknown>;
  const id = typeof o.assignment_id === 'string' ? o.assignment_id : '';
  if (!id) return null;
  const pct =
    typeof o.pct === 'number' ? clampPct(o.pct) : prev ? prev.pct : 0;
  const halted = o.halted === true;
  const reason = typeof o.reason === 'string' ? o.reason : halted && prev ? prev.reason : '';
  return { assignment_id: id, pct, halted, reason };
}

export function clampPct(n: number): number {
  if (!Number.isFinite(n)) return 0;
  return Math.max(0, Math.min(100, n));
}

// ---- version histogram + drift overlay (VAL-ROLLOUT-001/005) ----------------

export interface HistogramRow {
  // A single display label per version pair (agent_ver + cli_ver as the spine
  // ships them) — the pre-aggregated row, never re-derived from per-dev fan-out.
  version: string;
  count: number;
}

/** histogramRows projects the server's pre-aggregated version buckets into
 * sorted display rows (VAL-ROLLOUT-001). It reads ONLY the pre-aggregated
 * response — it never takes a per-dev list. */
export function histogramRows(buckets: VersionBucket[]): HistogramRow[] {
  return buckets
    .map((b) => ({
      version: versionLabel(b.agent_ver, b.cli_ver),
      count: b.count,
    }))
    .sort((a, b) => b.count - a.count || a.version.localeCompare(b.version));
}

export function versionLabel(agentVer: string, cliVer: string): string {
  const a = agentVer || '?';
  const c = cliVer || '?';
  return a === c ? a : `${a} / ${c}`;
}

/** maxCount is the histogram's tallest bar — the SVG scale denominator. */
export function maxCount(rows: HistogramRow[]): number {
  return rows.reduce((m, r) => Math.max(m, r.count), 0);
}
