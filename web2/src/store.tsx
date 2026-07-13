// Signals skeleton (FRONTEND-V2-DESIGN.md §1). The v2 app state lives here as
// @preact/signals; views read computed values and never recompute economics —
// all math is the shared authoritative model (web/src/econ/model.ts).
import { signal, computed } from '@preact/signals';
import { type Claim, evaluate, evaluateBands } from '../../web/src/econ/model.js';
import { defaultSections, methodById } from '../../web/src/econ/mock.js';

/** The active claim band the readouts show (proven / realistic / optimistic). */
export const claim = signal<Claim>('realistic');

/** Theme override: 'dark' | 'light' | null (follow the OS). Persisted so a chosen
 *  theme survives a reload. Applied to <html data-theme> by main.tsx. */
export const theme = signal<'dark' | 'light' | null>(readTheme());

function readTheme(): 'dark' | 'light' | null {
  try {
    const v = localStorage.getItem('tok2.theme');
    return v === 'dark' || v === 'light' ? v : null;
  } catch {
    return null;
  }
}
export function setTheme(v: 'dark' | 'light' | null): void {
  theme.value = v;
  try {
    if (v) localStorage.setItem('tok2.theme', v);
    else localStorage.removeItem('tok2.theme');
  } catch {
    /* storage unavailable — theme still applies for the session */
  }
}

/** Density override: 'comfortable' (default) | 'compact'. Persisted; applied to
 *  <html data-density> by main.tsx (compact tightens the spacing ladder in tokens). */
export const density = signal<'comfortable' | 'compact'>(readDensity());

function readDensity(): 'comfortable' | 'compact' {
  try {
    return localStorage.getItem('tok2.density') === 'compact' ? 'compact' : 'comfortable';
  } catch {
    return 'comfortable';
  }
}
export function setDensity(v: 'comfortable' | 'compact'): void {
  density.value = v;
  try {
    localStorage.setItem('tok2.density', v);
  } catch {
    /* storage unavailable — density still applies for the session */
  }
}

/** The population-default sectioned bar (mock; per-user weights are future work). */
export const sections = defaultSections;

/** A representative "current posture" — a small, honest set of applied recs used
 *  only to give Pulse a non-trivial preview readout. Preview-pilled everywhere;
 *  never presented as a measured fleet figure (honesty creed). */
const demoPosture = ['semble', 'cship', 'ponytail'].map(methodById);

/** Projected economics of the demo posture at the active claim band. */
export const evaluation = computed(() => evaluate(sections, demoPosture, claim.value));

/** All three claim bands at once (optimistic / realistic / proven) — feeds the
 *  Platonic bar's opt↔proven reach markers. */
export const bands = computed(() => evaluateBands(sections, demoPosture));

/** What a hub is currently making the chrome spine show. `mix` is a section id →
 *  weight map (Σ=1); `src` says WHY, so the spine can caption it honestly:
 *   - 'spend'  — the time-machine's windowed mix (the spine replays that window)
 *   - 'levers' — the applied lever stack's projected mix (the spine follows the
 *     stack live: apply a lever and the section it compresses visibly shrinks). */
export type SpineMix = { src: 'spend' | 'levers'; mix: Record<string, number> };

/** The published spine mix. null = the default population bar (every other hub).
 *  A hub sets it on mount/change and MUST clear it on unmount. */
export const spineMix = signal<SpineMix | null>(null);
