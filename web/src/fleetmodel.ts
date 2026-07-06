// Pure fleet decode/format model — NO framework imports, so the CI decode
// golden (cmd/tokenomicsd/spa_fleet_decode_test.go → web/test/fleet_decode_check.ts)
// runs it under node exactly as the browser bundle does.
//
// Honesty invariants owned here:
//  - consent status is an ENUMERATED lifecycle; anything else decodes
//    fail-closed to 'revoked' (P18/P20, VAL-FLEET-014) — unknown is NEVER
//    treated as granted.
//  - a missing figure renders "—", never a fabricated ×1 (P13,
//    VAL-FLEET-006).
//  - the hero delta sub-claim exists ONLY when the server ships a prior
//    baseline (VAL-FLEET-007) — no client-fabricated trends.
//  - the hero value is ONLY summary.aggregate_multiplier (ABSOLUTE); the
//    edit→preview FleetDelta RATIO is a different value and never crosses
//    into it (RES-3b, VAL-FLEET-005/008).
import type { DevState, FleetSummary, ConsentInfo } from './api.gen.js';

export type ConsentStatus = 'granted' | 'revoked' | 'pending' | 'purged';

const KNOWN_CONSENT_STATUSES: ReadonlySet<string> = new Set([
  'granted',
  'revoked',
  'pending',
  'purged',
]);

/** normalizeConsentStatus decodes the consent lifecycle fail-closed: any
 * unknown/missing value is treated as 'revoked' — consent-absent, never
 * granted (VAL-FLEET-014). */
export function normalizeConsentStatus(status: unknown): ConsentStatus {
  if (typeof status === 'string' && KNOWN_CONSENT_STATUSES.has(status)) {
    return status as ConsentStatus;
  }
  return 'revoked';
}

/** normalizeConsents coerces a row's consent block; a missing block is
 * consent-absent (fail-closed), never assumed granted. */
export function normalizeConsents(c: unknown): ConsentInfo {
  if (!c || typeof c !== 'object') {
    return { scopes: [], status: 'revoked' };
  }
  const raw = c as { scopes?: unknown; status?: unknown };
  return {
    scopes: Array.isArray(raw.scopes) ? raw.scopes.filter((s) => typeof s === 'string') : [],
    status: normalizeConsentStatus(raw.status),
  };
}

/** normalizeDev applies the fail-closed consent decode to one full fleet row
 * (snapshot path). */
export function normalizeDev(dev: DevState): DevState {
  return { ...dev, consents: normalizeConsents(dev.consents) };
}

/** normalizeTilePatch accepts BOTH tile-patch wire shapes — the contract's
 * nested `{dev_id, patch}` and a legacy flat `{dev_id, ...fields}` — and
 * returns one flat patch (null when it carries no usable dev_id). A patch
 * that carries a consent block gets the same fail-closed decode. */
export function normalizeTilePatch(payload: unknown): (Partial<DevState> & { dev_id: string }) | null {
  if (!payload || typeof payload !== 'object') return null;
  const raw = payload as { dev_id?: unknown; patch?: unknown };
  if (typeof raw.dev_id !== 'string' || raw.dev_id === '') return null;
  const body =
    raw.patch && typeof raw.patch === 'object'
      ? (raw.patch as Partial<DevState>)
      : (payload as Partial<DevState>);
  const flat: Partial<DevState> & { dev_id: string } = { ...body, dev_id: raw.dev_id };
  delete (flat as { patch?: unknown }).patch;
  if ('consents' in flat) {
    flat.consents = normalizeConsents(flat.consents);
  }
  return flat;
}

/** consentGranted gates every telemetry-bearing panel: only an explicit
 * 'granted' opens them (P18). */
export function consentGranted(dev: DevState): boolean {
  return normalizeConsentStatus(dev.consents?.status) === 'granted';
}

/** consentOff — the explicit "telemetry off / consent revoked" off-state
 * (VAL-FLEET-013): revoked or purged (a fail-closed unknown lands here too). */
export function consentOff(dev: DevState): boolean {
  const s = normalizeConsentStatus(dev.consents?.status);
  return s === 'revoked' || s === 'purged';
}

/** aggregateEligible mirrors the server's weighting rule (active + granted +
 * real multiplier). Used for panel gating and asserted by the decode golden:
 * an unknown consent status must make this false (VAL-FLEET-014). */
export function aggregateEligible(dev: DevState): boolean {
  return (
    dev.status === 'active' &&
    consentGranted(dev) &&
    typeof dev.multiplier_effective === 'number' &&
    dev.multiplier_effective > 0
  );
}

export type TileState = 'ok' | 'no-data' | 'consent-off' | 'pending-consent' | 'revoked';

/** tileState picks the tile's render mode; revoked device state wins over
 * consent state (a revoked dev is greyed+locked regardless). */
export function tileState(dev: DevState): TileState {
  if (dev.status === 'revoked' || dev.status === 'deprovisioned') return 'revoked';
  if (consentOff(dev)) return 'consent-off';
  if (normalizeConsentStatus(dev.consents?.status) === 'pending') return 'pending-consent';
  if (typeof dev.multiplier_effective === 'number' && dev.multiplier_effective > 0) return 'ok';
  return 'no-data';
}

// ---- formatting (honest-empty) --------------------------------------------------

/** formatMultiplier renders "×N.NN" — or "—" for absent/null/non-positive
 * (NEVER a fabricated ×1, VAL-FLEET-006). */
export function formatMultiplier(m: number | null | undefined): string {
  if (typeof m !== 'number' || !Number.isFinite(m) || m <= 0) return '—';
  const digits = m >= 10 ? 1 : 2;
  return '×' + m.toFixed(digits);
}

/** heroDelta returns the "delta vs prior period" sub-claim ONLY when the
 * server ships a positive prior baseline alongside a current figure; null
 * means: render NO delta sub-claim (VAL-FLEET-007). */
export function heroDelta(summary: FleetSummary | null | undefined): string | null {
  if (!summary) return null;
  const cur = summary.aggregate_multiplier;
  const prior = summary.aggregate_multiplier_prior;
  if (typeof cur !== 'number' || cur <= 0) return null;
  if (typeof prior !== 'number' || prior <= 0) return null;
  const pct = (cur / prior - 1) * 100;
  const sign = pct >= 0 ? '+' : '';
  return `${sign}${pct.toFixed(1)}% vs prior period`;
}

/** formatKPI renders a summary count verbatim, "—" when the summary (or the
 * field) is absent — degraded is visible, not zero-filled (P13). */
export function formatKPI(v: number | null | undefined): string {
  if (typeof v !== 'number' || !Number.isFinite(v)) return '—';
  return String(v);
}

// ---- viridis ramp (colorblind-safe sequential fill, VAL-FLEET-004) ----------------

// Standard viridis anchor stops (dark purple → yellow). Viridis is
// perceptually uniform and monotonically increasing in lightness — the
// property that makes it colorblind-safe (meaning is carried by lightness,
// and the numeric × is ALWAYS printed in-tile anyway — WCAG 1.4.1).
const VIRIDIS: Array<[number, number, number]> = [
  [68, 1, 84], // 0.00
  [59, 82, 139], // 0.25
  [33, 145, 140], // 0.50
  [94, 201, 98], // 0.75
  [253, 231, 37], // 1.00
];

// The heatboard normalizes ×1..×40 on a log curve (the theoretical-max band
// the product's score band uses); values outside clamp.
const RAMP_MIN = 1;
const RAMP_MAX = 40;

/** rampT maps a multiplier onto [0,1] log-normalized ×1→×40. */
export function rampT(m: number): number {
  if (!Number.isFinite(m) || m <= RAMP_MIN) return 0;
  if (m >= RAMP_MAX) return 1;
  return Math.log(m / RAMP_MIN) / Math.log(RAMP_MAX / RAMP_MIN);
}

/** viridisRGB interpolates the ramp at t∈[0,1]. */
export function viridisRGB(t: number): [number, number, number] {
  const x = Math.min(1, Math.max(0, t)) * (VIRIDIS.length - 1);
  const i = Math.min(VIRIDIS.length - 2, Math.floor(x));
  const f = x - i;
  const a = VIRIDIS[i];
  const b = VIRIDIS[i + 1];
  return [
    Math.round(a[0] + (b[0] - a[0]) * f),
    Math.round(a[1] + (b[1] - a[1]) * f),
    Math.round(a[2] + (b[2] - a[2]) * f),
  ];
}

/** relativeLuminance implements the WCAG 2.x formula. */
export function relativeLuminance([r, g, b]: [number, number, number]): number {
  const lin = [r, g, b].map((c) => {
    const s = c / 255;
    return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
  });
  return 0.2126 * lin[0] + 0.7152 * lin[1] + 0.0722 * lin[2];
}

/** tileColors returns the tile fill + a contrast-picked text color so the
 * in-tile numeric × stays readable across the whole ramp (≥4.5:1). */
export function tileColors(m: number): { bg: string; fg: string } {
  const rgb = viridisRGB(rampT(m));
  const lum = relativeLuminance(rgb);
  // Contrast vs white = (1.05)/(L+0.05); vs near-black #111 ≈ (L+0.05)/(0.0561).
  const contrastWhite = 1.05 / (lum + 0.05);
  const contrastDark = (lum + 0.05) / 0.0561;
  return {
    bg: `rgb(${rgb[0]},${rgb[1]},${rgb[2]})`,
    fg: contrastWhite >= contrastDark ? '#ffffff' : '#111111',
  };
}
