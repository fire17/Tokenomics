// Supported-browser floor (VAL-UI-010, P26 — no legacy-shim budget). Below the
// floor (Chrome/Edge < 111, Firefox < 113, Safari < 16.4) the SPA shows a
// SINGLE upgrade notice and does NOT attempt a degraded render. The gate is
// feature-based, not user-agent sniffing: it checks the load-bearing platform
// features the app hard-depends on. The floor versions above are exactly the
// engines where these features (CSS nesting, :has(), structuredClone, Array.at,
// container/logical-property support) all became available.
//
// isSupported is pure/injectable so it is node-verifiable (web/test/
// browserfloor_check.ts): pass a probe object simulating a below-floor engine.

export interface FeatureProbe {
  structuredClone: boolean;
  arrayAt: boolean;
  cssHas: boolean;
  cssSupports: boolean;
}

/** probeFeatures samples the current environment's load-bearing features. */
export function probeFeatures(): FeatureProbe {
  const cssHas =
    typeof CSS !== 'undefined' &&
    typeof CSS.supports === 'function' &&
    // :has() is the newest of our load-bearing selectors; its support tracks
    // the floor engines above.
    CSS.supports('selector(:has(*))');
  return {
    structuredClone: typeof structuredClone === 'function',
    arrayAt: typeof Array.prototype.at === 'function',
    cssHas,
    cssSupports: typeof CSS !== 'undefined' && typeof CSS.supports === 'function',
  };
}

/** isSupported returns true only when every load-bearing feature is present.
 * A single missing feature drops the engine below the floor. */
export function isSupported(probe: FeatureProbe = probeFeatures()): boolean {
  return probe.structuredClone && probe.arrayAt && probe.cssSupports && probe.cssHas;
}

/** upgradeNoticeHTML is the SINGLE below-floor notice — no partial app renders
 * behind it. Kept as a static string (i18n `en` fallback) because a below-floor
 * engine may not run the full module graph. */
export function upgradeNoticeHTML(): string {
  return (
    '<div class="browser-unsupported" role="alert" data-browser-floor="unsupported">' +
    '<h1>Unsupported browser</h1>' +
    '<p>This admin console needs a current browser. Please upgrade to a recent ' +
    'Chrome, Edge, Firefox, or Safari.</p>' +
    '</div>'
  );
}
