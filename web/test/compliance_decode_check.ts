// CI check for VAL-FLEET-020: the SPA's compliance-panel decode target is the
// cr2 policy.CentralReport — reconcile.per_rec is []RecOutcome{ id; state
// policy.State; known,detected,compliant,pending_restart bool; err } — NOT the
// phantom applyplan.Report / RecCompliance{ desired, detected string } shape
// that spine/T2/T3 sketched and that never existed (RES-5).
//
// Compiled by the Go harness (cmd/tokenomicsd/spa_compliance_decode_test.go) with
// the same esbuild toolchain the SPA build uses, executed under node, importing
// the PRODUCTION web/src/detail.types.ts — so this proves the shipped decoder,
// not a copy. A failed assertion exits non-zero.
import {
  decodeComplianceReport,
  decodeRecOutcome,
  recCompliant,
  type RecOutcome,
} from '../src/detail.types.js';

function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    process.exit(1);
  }
}

// A real cr2 CentralReport as the spine ships it (policy.CentralReport → the
// inventory `compliance_report`). State is the typed policy.State enum string;
// known/detected/compliant/pending_restart are booleans.
const cr2 = {
  schema_version: 'cr2',
  generated_at: '2026-07-02T12:00:00Z',
  reconcile: {
    policy_rev: 'rev-abc',
    applied_rev: 'rev-abc',
    per_rec: [
      { id: 'plan-arbitrage', state: 'required', known: true, detected: true, compliant: true, pending_restart: false },
      { id: 'codex-utilization', state: 'required', known: true, detected: false, compliant: false, pending_restart: false },
      { id: 'legacy-flag', state: 'forbidden', known: true, detected: true, compliant: false, pending_restart: false },
    ],
    violations: [{ kind: 'sensitive-work-on-personal-auth', detail: 'observed' }],
    converged: false,
    from_cache: false,
    eff_current: 2.1,
    eff_desired: 3.4,
    delta: 1.62,
    formula: '3.4 / 2.1',
  },
};

const report = decodeComplianceReport(cr2);
assert(report !== null, 'a cr2 CentralReport must decode');
assert(report!.schema_version === 'cr2', 'schema_version decodes as "cr2"');
assert(report!.reconcile !== null && report!.reconcile !== undefined, 'reconcile brief present');
const perRec = report!.reconcile!.per_rec;
assert(Array.isArray(perRec) && perRec.length === 3, 'reconcile.per_rec is the RecOutcome array');

const r0 = perRec[0];
// State decodes as the policy.State ENUM string.
assert(typeof r0.state === 'string', 'RecOutcome.state decodes as a string enum');
assert(r0.state === 'required', 'RecOutcome.state carries the policy.State value verbatim');
// Known/Detected are BOOLEANS (the load-bearing shape assertion, VAL-FLEET-020).
assert(typeof r0.known === 'boolean' && r0.known === true, 'RecOutcome.known decodes as a boolean');
assert(typeof r0.detected === 'boolean' && r0.detected === true, 'RecOutcome.detected decodes as a boolean');
assert(typeof r0.compliant === 'boolean' && r0.compliant === true, 'RecOutcome.compliant decodes as a boolean');
assert(typeof r0.pending_restart === 'boolean', 'RecOutcome.pending_restart decodes as a boolean');
// A required-but-undetected rec is honestly not-compliant.
assert(recCompliant(perRec[1]) === false, 'a required, undetected rec is not compliant');
// A forbidden-and-present rec is not compliant (cr2 Verdict semantics).
assert(recCompliant(perRec[2]) === false, 'a forbidden, present rec is not compliant');

// THE anti-shape assertion: the phantom applyplan.Report / RecCompliance
// {desired, detected: string} is NOT the decode target. Feeding that shape:
//  - its STRING `detected` must NOT be coerced to a truthy boolean (stays false);
//  - there is no `desired` field on the target RecOutcome;
//  - the object is honestly not-compliant.
const phantom = { rec_id: 'x', desired: 'required', detected: 'installed' } as unknown;
const decoded: RecOutcome = decodeRecOutcome(phantom);
assert(typeof decoded.detected === 'boolean', 'phantom `detected: string` decodes to a boolean, never a string');
assert(decoded.detected === false, 'a string `detected` is not truthy-coerced (fail-closed)');
assert((decoded as unknown as Record<string, unknown>).desired === undefined, 'the target shape has no `desired` field');
assert(decoded.id === '', 'the phantom `rec_id` key is NOT the target `id` (owner shape wins)');
assert(recCompliant(decoded) === false, 'the phantom shape is never treated as compliant');

// A completely empty/garbage report decodes to null (no fabricated compliance).
assert(decodeComplianceReport(null) === null, 'null compliance_report → null');
assert(decodeComplianceReport({ schema_version: 'cr2' }).reconcile === null, 'a report with no reconcile → reconcile null');

console.log('compliance-decode OK: cr2 CentralReport RecOutcome shape (state enum + bool known/detected); the {desired,detected:string} phantom is rejected (VAL-FLEET-020)');
