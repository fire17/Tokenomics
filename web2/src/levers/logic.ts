// The Levers hub's pure decision layer — framework-free (no preact, no DOM, no
// router) so the plan projection + goal solver are provable under node and the
// panels (plans.tsx, goal.tsx) are thin renders over it. Mirrors the v1 split of
// econ/sim.ts (pure) vs views/simulator.tsx (render). All economics come from the
// shared authoritative model; this file never reimplements the math.
import type { Section, Method, Claim, Evaluation } from '../../../web/src/econ/model.js';
import { evaluate } from '../../../web/src/econ/model.js';
import { activeApplications, effectiveMethods, type Applied } from '../../../web/src/econ/sim.js';
import { defaultSections } from '../../../web/src/econ/mock.js';

// ---- plans -------------------------------------------------------------------

export const STORAGE_KEY = 'tok2.levers.plans';

export interface Plan {
  id: string;
  name: string;
  applied: Applied[];
  sections: Section[];
  createdAt: number;
}

/** Read saved plans (localStorage). Never throws — a corrupt/absent store is []. */
export function loadPlans(): Plan[] {
  try {
    const raw = localStorage.getItem(STORAGE_KEY);
    if (!raw) return [];
    const v = JSON.parse(raw);
    return Array.isArray(v) ? (v as Plan[]) : [];
  } catch {
    return [];
  }
}

/** Persist the plan list. No-op if storage is unavailable (plans live for the
 *  session only). */
export function savePlans(plans: Plan[]): void {
  try {
    localStorage.setItem(STORAGE_KEY, JSON.stringify(plans));
  } catch {
    /* storage unavailable */
  }
}

/** The honest projection of a stack: suppress non-compounding overlaps, lower to
 *  effective methods, then the shared evaluate — identical to the sim's math, so a
 *  saved plan's numbers match the bar it was saved from. */
export function projectStack(applied: Applied[], sections: Section[], methods: Method[], claim: Claim): Evaluation {
  const { active } = activeApplications(applied, methods, sections);
  const eff = effectiveMethods(active, methods, sections);
  return evaluate(sections, eff, claim);
}

/** Count of sections whose weight was moved off the population default. */
export function weightEdits(sections: Section[]): number {
  const base = new Map(defaultSections.map((s) => [s.id, s.weight]));
  return sections.reduce((n, s) => n + (Math.abs((base.get(s.id) ?? s.weight) - s.weight) > 1e-4 ? 1 : 0), 0);
}

// ---- goal path ---------------------------------------------------------------

export interface GoalResult {
  current: number;
  projected: number;
  picks: Method[];
  reached: boolean;
  reachable: boolean;
}

/** Greedy goal solver on the realistic band: repeatedly add the single unapplied
 *  lever that most improves the projected multiplier, until the target is met or
 *  nothing improves. Overlap suppression is honored (projectStack), so it never
 *  fabricates a stack the engine's non-compounding rule would collapse. Pure. */
export function goalPath(target: number, applied: Applied[], methods: Method[], sections: Section[]): GoalResult {
  const claim = 'realistic' as const;
  const current = projectStack(applied, sections, methods, claim).multiplier;
  if (current >= target) return { current, projected: current, picks: [], reached: true, reachable: true };

  const inStack = new Set(applied.map((a) => a.methodId));
  const remaining = methods.filter((m) => !inStack.has(m.id));
  const picked = new Set<string>();
  const working: Applied[] = [...applied];
  const picks: Method[] = [];

  for (;;) {
    let best: Method | null = null;
    let bestMult = projectStack(working, sections, methods, claim).multiplier;
    for (const m of remaining) {
      if (picked.has(m.id)) continue;
      const trial = [...working, { methodId: m.id, scope: 'bar' }];
      const mult = projectStack(trial, sections, methods, claim).multiplier;
      if (mult > bestMult + 1e-9) { bestMult = mult; best = m; }
    }
    if (!best) break;
    picks.push(best);
    picked.add(best.id);
    working.push({ methodId: best.id, scope: 'bar' });
    if (bestMult >= target) break;
  }

  const projected = projectStack(working, sections, methods, claim).multiplier;
  return { current, projected, picks, reached: false, reachable: projected >= target - 1e-9 };
}
