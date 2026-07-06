// CI check for VAL-FLEET-014: the SPA's fleet decode model treats an
// unrecognized `consents.status` fail-closed as `revoked` (P18/P20) — an
// unknown lifecycle state is consent-ABSENT, never granted. This pins the
// honesty invariant at the decode layer: a device whose status the server
// ships as some future/garbage string must (a) have its telemetry panels
// gated, (b) be EXCLUDED from the aggregate weighting, and (c) render its
// explicit off-state — never a fabricated metric.
//
// Compiled by the Go test harness (cmd/tokenomicsd/spa_fleet_decode_test.go)
// with the same esbuild toolchain the SPA build uses and executed under node,
// importing the PRODUCTION web/src/fleetmodel.ts — so this proves the shipped
// code, not a copy. A failed assertion exits non-zero.
import {
  normalizeConsentStatus,
  normalizeConsents,
  normalizeDev,
  consentGranted,
  consentOff,
  aggregateEligible,
  tileState,
} from '../src/fleetmodel.js';
import type { DevState } from '../src/api.gen.js';

function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    process.exit(1);
  }
}

// A device the server describes with an UNKNOWN consent lifecycle value, but
// which otherwise looks fully "live" (active, real multiplier). The trap: a
// naive decode would treat the row as granted and light it up.
const unknownDev = {
  dev_id: 'dev-x',
  status: 'active',
  multiplier_effective: 5,
  consents: { scopes: ['economics'], status: 'super-duper-admin' },
} as unknown as DevState;

// 1) The primitive: any unrecognized status → 'revoked'.
assert(normalizeConsentStatus('super-duper-admin') === 'revoked', 'unknown status must fail-closed to revoked');
assert(normalizeConsentStatus('') === 'revoked', 'empty status must fail-closed to revoked');
assert(normalizeConsentStatus(undefined) === 'revoked', 'missing status must fail-closed to revoked');
assert(normalizeConsentStatus(null) === 'revoked', 'null status must fail-closed to revoked');
assert(normalizeConsentStatus(42) === 'revoked', 'non-string status must fail-closed to revoked');

// 2) Known lifecycle values still pass through verbatim (fail-closed ≠ clobber).
assert(normalizeConsentStatus('granted') === 'granted', 'granted must pass through');
assert(normalizeConsentStatus('revoked') === 'revoked', 'revoked must pass through');
assert(normalizeConsentStatus('pending') === 'pending', 'pending must pass through');
assert(normalizeConsentStatus('purged') === 'purged', 'purged must pass through');

// 3) normalizeConsents coerces the whole block; a missing/garbage block is
//    consent-absent, never assumed granted.
assert(normalizeConsents({ scopes: ['economics'], status: 'wat' }).status === 'revoked', 'block w/ unknown status → revoked');
assert(normalizeConsents(null).status === 'revoked', 'null block → revoked');
assert(normalizeConsents(undefined).status === 'revoked', 'undefined block → revoked');
assert(JSON.stringify(normalizeConsents(null).scopes) === '[]', 'null block → empty scopes (no fabrication)');

// 4) normalizeDev applies the fail-closed decode to the full row.
const nd = normalizeDev(unknownDev);
assert(nd.consents!.status === 'revoked', 'normalizeDev fail-closes the row consent status');

// 5) THE contract assertions — an unknown status is NEVER treated as granted:
//    panels gated, excluded from the aggregate, off-state rendered.
assert(consentGranted(unknownDev) === false, 'unknown status must NOT be treated as granted (panels gated)');
assert(aggregateEligible(unknownDev) === false, 'unknown status must be EXCLUDED from the aggregate weighting');
assert(consentOff(unknownDev) === true, 'unknown status must count as the consent off-state');
assert(tileState(unknownDev) === 'consent-off', 'unknown status must render the off-state tile, never "ok"');

// 6) Control: an otherwise-identical GRANTED device IS eligible — proving the
//    exclusion above is the unknown-status decode, not a blanket false.
const grantedDev = {
  dev_id: 'dev-y',
  status: 'active',
  multiplier_effective: 5,
  consents: { scopes: ['economics'], status: 'granted' },
} as unknown as DevState;
assert(consentGranted(grantedDev) === true, 'granted control device must be granted');
assert(aggregateEligible(grantedDev) === true, 'granted control device must be aggregate-eligible');
assert(tileState(grantedDev) === 'ok', 'granted control device with a real multiplier renders ok');

console.log('fleet-decode OK: unknown consents.status fails closed to revoked — gated, aggregate-excluded, off-state (VAL-FLEET-014)');
