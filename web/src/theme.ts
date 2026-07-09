// Canonical theme palette manifest (VAL-UI-003). This is the SINGLE SOURCE the
// palette validator (web/test/palette_check.ts) checks — the dark values mirror
// the :root block in styles.css and the light values mirror the
// @media (prefers-color-scheme: light) block. Keeping the numbers here as data
// lets the build assert WCAG contrast over BOTH themes and fail on a violation,
// without parsing CSS.
//
// Floors: body/label text ≥ 4.5:1 against its background; graphic/UI marks
// (bars, rails, badges) ≥ 3:1 (WCAG 2.2 AA — 1.4.3 / 1.4.11).

export interface Theme {
  name: string;
  bg: string; // primary surface behind text
  panel: string; // card surface (drawers, rails, tiles)
  text: string; // primary body text
  text2: string; // secondary text
  muted: string; // tertiary/label text
  accent: string; // primary graphic accent
  good: string; // rail fill / positive graphic
  warn: string; // drift / caution graphic
  crit: string; // halt / error graphic
  viz: string; // histogram bar fill
  ringTrack: string; // rail track (graphic vs panel)
}

export const dark: Theme = {
  name: 'dark',
  bg: '#0b0e14',
  panel: '#161b26',
  text: '#e9ecf3',
  text2: '#b7bfcf',
  muted: '#8b94a8',
  accent: '#8ba0ff', // accent-strong (the on-panel text/graphic tone)
  good: '#37c98f',
  warn: '#e8b24d',
  crit: '#ee6f6f',
  viz: '#3fc0a2',
  ringTrack: '#232b3a',
};

export const light: Theme = {
  name: 'light',
  bg: '#f6f7fb',
  panel: '#ffffff',
  text: '#14181f',
  text2: '#3a4453',
  muted: '#5c6675',
  accent: '#2b3fb0',
  good: '#0f7a53',
  warn: '#8a5a00',
  crit: '#b3261e',
  viz: '#0f7a6b',
  ringTrack: '#d3d9e4',
};

export const themes: Theme[] = [dark, light];

// TextPair / GraphicPair enumerate the contrast relationships the app relies on.
export interface Pair {
  fg: keyof Theme;
  bg: keyof Theme;
  desc: string;
}

// Text pairs must hold ≥ 4.5:1.
export const textPairs: Pair[] = [
  { fg: 'text', bg: 'bg', desc: 'body text on page' },
  { fg: 'text', bg: 'panel', desc: 'body text on panel' },
  { fg: 'text2', bg: 'bg', desc: 'secondary text on page' },
  { fg: 'text2', bg: 'panel', desc: 'secondary text on panel' },
  { fg: 'muted', bg: 'bg', desc: 'muted/label text on page' },
  { fg: 'muted', bg: 'panel', desc: 'muted/label text on panel' },
  { fg: 'crit', bg: 'panel', desc: 'halt label on panel' },
  { fg: 'bg', bg: 'warn', desc: 'draft chip text on amber' },
];

// Graphic pairs (bars, rails, badges) must hold ≥ 3:1. The information-bearing
// boundary of the rail is the FILL against the TRACK (where the rolled-out
// fraction ends), not the decorative track against the panel — so the rail
// pairs check fill-vs-track (WCAG 1.4.11 — the meaningful visual boundary).
export const graphicPairs: Pair[] = [
  { fg: 'good', bg: 'ringTrack', desc: 'rail fill vs track' },
  { fg: 'crit', bg: 'ringTrack', desc: 'halted rail fill vs track' },
  { fg: 'good', bg: 'panel', desc: 'rail fill on panel' },
  { fg: 'crit', bg: 'panel', desc: 'halted rail on panel' },
  { fg: 'viz', bg: 'panel', desc: 'histogram bar on panel' },
  { fg: 'accent', bg: 'panel', desc: 'accent graphic on panel' },
  { fg: 'warn', bg: 'panel', desc: 'drift mark on panel' },
];

// ---- WCAG relative luminance + contrast (no dependency) ----------------------

function srgbToLinear(c: number): number {
  const s = c / 255;
  return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
}

export function relLuminance(hex: string): number {
  const h = hex.replace('#', '');
  const r = parseInt(h.slice(0, 2), 16);
  const g = parseInt(h.slice(2, 4), 16);
  const b = parseInt(h.slice(4, 6), 16);
  return 0.2126 * srgbToLinear(r) + 0.7152 * srgbToLinear(g) + 0.0722 * srgbToLinear(b);
}

/** contrastRatio returns the WCAG contrast ratio (1..21) between two hex colors. */
export function contrastRatio(fg: string, bg: string): number {
  const l1 = relLuminance(fg);
  const l2 = relLuminance(bg);
  const lighter = Math.max(l1, l2);
  const darker = Math.min(l1, l2);
  return (lighter + 0.05) / (darker + 0.05);
}

export const TEXT_FLOOR = 4.5;
export const GRAPHIC_FLOOR = 3.0;

export interface Violation {
  theme: string;
  kind: 'text' | 'graphic';
  desc: string;
  ratio: number;
  floor: number;
}

/** validateThemes checks every text pair ≥ 4.5:1 and every graphic pair ≥ 3:1
 * across ALL themes; returns the list of violations (empty = pass). */
export function validateThemes(list: Theme[] = themes): Violation[] {
  const out: Violation[] = [];
  for (const th of list) {
    for (const p of textPairs) {
      const ratio = contrastRatio(th[p.fg] as string, th[p.bg] as string);
      if (ratio < TEXT_FLOOR) out.push({ theme: th.name, kind: 'text', desc: p.desc, ratio, floor: TEXT_FLOOR });
    }
    for (const p of graphicPairs) {
      const ratio = contrastRatio(th[p.fg] as string, th[p.bg] as string);
      if (ratio < GRAPHIC_FLOOR) out.push({ theme: th.name, kind: 'graphic', desc: p.desc, ratio, floor: GRAPHIC_FLOOR });
    }
  }
  return out;
}
