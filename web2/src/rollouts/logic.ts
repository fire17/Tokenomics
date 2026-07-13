// Rollouts hub pure layer — framework-free (no preact, no DOM) so plan intake,
// blast-radius dry-run, and the active/history split are node-verifiable and the
// panels stay thin renders. Plan projection reuses the Levers decision layer
// (levers/logic.ts) — one source of truth for a stack's economics. The live
// RolloutStatus/RingState types mirror the server JSON (internal/server/rollout.go)
// so GET /v1/rollouts binds verbatim.
import type { Section, Method, Claim } from '../../../web/src/econ/model.js';
import type { Applied } from '../../../web/src/econ/sim.js';
import { type Plan, loadPlans, projectStack } from '../levers/logic.js';

export type { Plan } from '../levers/logic.js';
export { loadPlans } from '../levers/logic.js';

// ---- live rollout wire shape (mirrors internal/server/rollout.go) ------------

/** One ring of a staged rollout — its selector, snapshotted membership, and live
 *  applied/failed tallies. Rendered verbatim from GET /v1/rollouts. */
export interface RingState {
  name: string;
  selector: string; // "*" | "team:<id>" | "dev:<id>"
  members: string[];
  applied: string[];
  failed: string[];
  state: string; // pending|active|passed|failed
  entered_at?: string;
  success_threshold?: number;
  failure_threshold?: number;
}

export interface RolloutStatus {
  id: string;
  assignment_id?: string;
  config_id: string;
  rev: string;
  target: string;
  state: string; // pending|running|complete|rolled_back|aborted|failed
  rings: RingState[];
  current_ring: number;
  reason?: string;
  approval_id?: string;
  created_by?: string;
  created_at: string;
  updated_at: string;
}

/** Terminal rollout states (finished, one way or another) — read tolerantly so a
 *  new spine vocabulary never mislabels a live rollout as history. */
export function isTerminal(state: string): boolean {
  return /complete|rolled?_?back|abort|fail/i.test(state);
}

/** Split the single GET /v1/rollouts list into what is still acting vs history. */
export function splitActiveHistory(rollouts: RolloutStatus[]): { active: RolloutStatus[]; history: RolloutStatus[] } {
  const active: RolloutStatus[] = [];
  const history: RolloutStatus[] = [];
  for (const ro of rollouts) (isTerminal(ro.state) ? history : active).push(ro);
  return { active, history };
}

/** A ring's progress fraction 0..1 from its live applied/member tallies. */
export function ringProgress(r: RingState): number {
  const n = r.members.length;
  return n > 0 ? Math.min(1, r.applied.length / n) : (r.state === 'passed' ? 1 : 0);
}

// ---- install phases (derived from LIVE ring state, never hardcoded) ----------

/** The install lifecycle every device walks. Fixed and honest. */
export const INSTALL_PHASES = ['queued', 'verifying', 'downloading', 'applying', 'converged'] as const;

/** How many phases the LIVE rollout state PROVES complete (the rest render as
 *  not-yet-reached). The server reports ring membership + applied/failed tallies,
 *  not per-phase checkpoints, so this derives only what those tallies actually
 *  support — and never claims 'converged' before the rollout is complete:
 *    terminal-complete             → all phases
 *    every member of the ring applied → through 'applying'
 *    some members applied            → those devices verified + downloaded
 *    ring active, none applied yet   → 'verifying'
 *    ring pending / no ring          → 'queued' only  */
export function phasesDone(ro: RolloutStatus): number {
  // 'complete' is the server's terminal-success spine word; 'passed' is accepted
  // forward-tolerantly (it is today only a RingState word — if the rollout spine ever
  // adopts it, this reads it as success rather than silently stalling at 'applying').
  if (/^(complete|passed)$/i.test(ro.state)) return INSTALL_PHASES.length;
  const ring = ro.rings[ro.current_ring];
  if (!ring || ring.state === 'pending') return 1;
  if (ring.members.length > 0 && ring.applied.length >= ring.members.length) return 4;
  if (ring.applied.length > 0) return 3;
  return 2;
}

// ---- plan intake -------------------------------------------------------------

/** Read the ?plan=<id> hand-off from Levers against the saved plan store. Pure:
 *  takes the query string + the plan list so it runs under node. */
export function planFromSearch(search: string, plans: Plan[]): Plan | null {
  const m = /[?&]plan=([^&]+)/.exec(search);
  if (!m) return null;
  const id = decodeURIComponent(m[1]);
  return plans.find((p) => p.id === id) ?? null;
}

/** Convenience for the browser: resolve the current URL's ?plan against storage. */
export function currentPlan(): Plan | null {
  return planFromSearch(typeof location !== 'undefined' ? location.search : '', loadPlans());
}

/** The plan's projected economics at a claim band — the SAME honest, overlap-
 *  suppressed pipeline the Levers bar showed. */
export function planProjection(plan: Plan, methods: Method[], claim: Claim) {
  return projectStack(plan.applied as Applied[], plan.sections as Section[], methods, claim);
}

// ---- ring presets + blast-radius dry-run -------------------------------------

/** A ring preset: cumulative reach fractions per ring (last is always 1 = fleet). */
export interface RingPreset {
  id: string;
  pcts: number[];
}

export const RING_PRESETS: RingPreset[] = [
  { id: 'canary', pcts: [0.05, 0.25, 1] }, // 5% canary → 25% → whole fleet
  { id: 'half', pcts: [0.1, 0.5, 1] },
  { id: 'direct', pcts: [1] }, // straight to the whole fleet
];

export interface BlastRing {
  index: number;
  cumPct: number; // cumulative reach (0..1)
  cumCount: number; // devices reached through this ring
  addCount: number; // devices this ring adds over the previous
}

/** Dry-run blast radius: turn a preset + fleet size into per-ring device counts.
 *  Pure — the fleet size is a preview estimate until a live fleet count wires. */
export function blastRadius(preset: RingPreset, fleetSize: number): BlastRing[] {
  let prevCum = 0;
  return preset.pcts.map((pct, index) => {
    const cumPct = Math.max(0, Math.min(1, pct));
    const cumCount = Math.round(cumPct * fleetSize);
    const addCount = Math.max(0, cumCount - prevCum);
    prevCum = cumCount;
    return { index, cumPct, cumCount, addCount };
  });
}

/** A preview fleet size until a live fleet-count route wires (honesty: pilled). */
export const MOCK_FLEET_SIZE = 128;
