// CI check for the supported-browser floor (VAL-UI-010) on the REAL production
// module web/src/browserfloor.ts. A failed assertion exits non-zero.
import { isSupported, upgradeNoticeHTML, type FeatureProbe } from '../src/browserfloor.js';

function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    process.exit(1);
  }
}

const modern: FeatureProbe = { structuredClone: true, arrayAt: true, cssHas: true, cssSupports: true };
assert(isSupported(modern) === true, 'a modern engine (all features) is supported');

// A single missing load-bearing feature drops the engine below the floor — the
// app must not attempt a degraded render.
for (const missing of ['structuredClone', 'arrayAt', 'cssHas', 'cssSupports'] as (keyof FeatureProbe)[]) {
  const probe = { ...modern, [missing]: false };
  assert(isSupported(probe) === false, `missing ${missing} → below floor (VAL-UI-010)`);
}

// The upgrade notice is a SINGLE, self-contained block (no partial app markup).
const html = upgradeNoticeHTML();
assert(html.includes('data-browser-floor="unsupported"'), 'notice carries the below-floor marker');
assert(html.includes('upgrade') || html.includes('Unsupported'), 'notice tells the user to upgrade');
assert(!html.includes('<main') && !html.includes('app-shell'), 'notice contains NO partial-app markup');

console.log('browser-floor OK: modern supported; any missing load-bearing feature → single upgrade notice (VAL-UI-010)');
