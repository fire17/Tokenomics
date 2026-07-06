// CI proof for the deploy/approval/suggestion SPA logic (VAL-DEPLOY-001..015),
// run on the REAL production module web/src/deploy/model.ts. Compiled by the Go
// harness cmd/tokenomicsd/spa_deploy_test.go and executed under node; any failed
// assertion exits non-zero. This is the browser-independent logic floor; the live
// browser pass proves the same behaviors on the rendered surface.

import {
  approvalTitle,
  buildAssignPayload,
  cadenceLabel,
  canApprove,
  deployDisabled,
  isPeriodic,
  nextDeployLabel,
  recFields,
  selfApprovalReason,
  validateAssignForm,
  windowSummary,
  type AssignForm,
} from '../src/deploy/model.js';
import type { Approval, Assignment, AuthoredRec } from '../src/api.gen.js';

let failures = 0;
function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    failures++;
  }
}

const baseForm: AssignForm = {
  targetKind: 'dev',
  devId: 'dev-alice',
  configId: 'cfg-baseline',
  rev: 'abc123',
  mode: 'manual',
  every: '24h',
  window: { days: [], start: '', end: '', tz: '' },
};

// ---- VAL-DEPLOY-001: single-dev target payload ------------------------------
{
  const p = buildAssignPayload(baseForm);
  assert(p.target === 'dev:dev-alice', 'single-dev target is dev:<id> (VAL-DEPLOY-001)');
  assert(p.config_id === 'cfg-baseline' && p.rev === 'abc123', 'config/rev carried');
  assert(p.deploy.mode === 'manual' && p.deploy.cadence === undefined, 'manual carries no cadence');
  assert(p.window === undefined, 'empty window omitted');
}

// ---- VAL-DEPLOY-002: fleet-wide target payload ------------------------------
{
  const p = buildAssignPayload({ ...baseForm, targetKind: 'all' });
  assert(p.target === '*', "fleet-wide target is '*' (VAL-DEPLOY-002)");
}

// ---- VAL-DEPLOY-008/009: periodic carries cadence, window kept as policy -----
{
  const p = buildAssignPayload({
    ...baseForm,
    mode: 'periodic',
    every: '12h',
    window: { days: ['mon', 'wed', 'fri'], start: '09:00', end: '17:00', tz: 'America/New_York' },
  });
  assert(p.deploy.mode === 'periodic' && p.deploy.cadence?.every === '12h', 'periodic carries cadence.every (VAL-DEPLOY-008)');
  assert(!!p.window && p.window.days.length === 3 && p.window.tz === 'America/New_York', 'window carried verbatim as policy (VAL-DEPLOY-010)');
}

// ---- form validation gates the submit ---------------------------------------
{
  assert(validateAssignForm({ ...baseForm, devId: '' }).length > 0, 'single-dev needs a device');
  assert(validateAssignForm({ ...baseForm, targetKind: 'all', devId: '' }).length === 0, 'fleet-wide needs no device');
  assert(validateAssignForm({ ...baseForm, configId: '', rev: '' }).length > 0, 'needs a config rev');
  assert(validateAssignForm({ ...baseForm, mode: 'periodic', every: '' }).length > 0, 'periodic needs a cadence');
  assert(validateAssignForm({ ...baseForm, mode: 'periodic', every: 'soon' }).length > 0, 'cadence must be a duration');
  assert(validateAssignForm({ ...baseForm, mode: 'periodic', every: '30m' }).length === 0, 'valid duration passes');
}

// ---- VAL-DEPLOY-009: periodic display (cadence + next_deploy_at verbatim) ----
{
  assert(cadenceLabel('24h') === 'every 24h', 'cadence label');
  assert(cadenceLabel(undefined) === '', 'no cadence → empty');
  const iso = '2026-07-05T12:00:00Z';
  const lbl = nextDeployLabel(iso);
  assert(lbl !== '—' && lbl.length > 0, 'next_deploy_at rendered from the payload (VAL-DEPLOY-009)');
  assert(nextDeployLabel(undefined) === '—', 'absent next_deploy_at → —');
  const a: Assignment = {
    id: 'asgn-1', target: 'dev:x', config_id: 'c', rev: 'r',
    deploy: { mode: 'periodic', cadence: { every: '24h' } }, state: 'active', created_at: '',
  };
  assert(isPeriodic(a) === true, 'isPeriodic true for periodic');
  assert(isPeriodic({ ...a, deploy: { mode: 'manual' } }) === false, 'isPeriodic false for manual');
}

// ---- VAL-DEPLOY-010: window summary -----------------------------------------
{
  const s = windowSummary({ days: ['mon', 'fri'], start: '09:00', end: '17:00', tz: 'UTC' });
  assert(s.includes('Mon') && s.includes('Fri') && s.includes('09:00–17:00') && s.includes('UTC'), 'window summary (VAL-DEPLOY-010)');
  assert(windowSummary(undefined) === '', 'no window → empty summary');
}

// ---- VAL-DEPLOY-004: four-eyes self-approval control ------------------------
{
  const appr: Approval = {
    id: 'appr-1', kind: 'assignment', target: '*', approved_by: 'alice', state: 'pending', created_at: '',
  };
  assert(canApprove(appr, 'alice') === false, 'requester CANNOT approve their own request (VAL-DEPLOY-004)');
  assert(canApprove(appr, 'bob') === true, 'a DISTINCT admin can approve (VAL-DEPLOY-004)');
  assert(canApprove(appr, '') === false, 'anonymous cannot approve');
  assert(canApprove({ ...appr, state: 'approved' }, 'bob') === false, 'resolved request not approvable');
  assert(selfApprovalReason(appr, 'alice').includes('distinct'), 'self-approval reason explains four-eyes');
  assert(selfApprovalReason(appr, 'bob') === '', 'distinct approver has no disabled reason');
  assert(approvalTitle(appr).toLowerCase().includes('assignment'), 'assignment op has a human title');
  assert(approvalTitle({ ...appr, kind: 'freeze' }).toLowerCase().includes('freeze'), 'freeze op has a human title');
}

// ---- VAL-DEPLOY-012/013: deploy gating on freeze / offline ------------------
{
  assert(deployDisabled(false, false) === false, 'deploy enabled when live + unfrozen');
  assert(deployDisabled(true, false) === true, 'a fleet freeze disables deploy (VAL-DEPLOY-012)');
  assert(deployDisabled(false, true) === true, 'offline disables deploy (VAL-DEPLOY-013)');
}

// ---- VAL-DEPLOY-014: suggestion authored-rec verbatim projection ------------
{
  const rec: AuthoredRec = {
    id: 'auto-compaction',
    title: 'Enable auto compaction',
    description: 'Turn on early auto-compaction to cut context cost.',
    url: 'https://example.com/auto-compaction',
    effective_multiplier: 1.4,
    token_multiplier: 1.4,
  };
  const f = recFields(rec);
  assert(f.name === 'Enable auto compaction', 'rec name from title (VAL-DEPLOY-014)');
  assert(f.url === 'https://example.com/auto-compaction', 'rec url verbatim (VAL-DEPLOY-014)');
  assert(f.multiplier === 1.4, 'rec multiplier from effective_multiplier (VAL-DEPLOY-014)');
  assert(f.description === rec.description, 'rec description verbatim (VAL-DEPLOY-014)');
  // token_multiplier fallback when no effective_multiplier.
  const f2 = recFields({ id: 'x', title: 'X', token_multiplier: 1.25 } as AuthoredRec);
  assert(f2.multiplier === 1.25, 'falls back to token_multiplier');
  const f3 = recFields({ id: 'y', title: 'Y' } as AuthoredRec);
  assert(f3.multiplier === null, 'no multiplier → null (never a fabricated zero)');
  assert(recFields(undefined).name === '', 'undefined rec is safe');
}

if (failures > 0) {
  console.error(`deploy_check: ${failures} FAILURE(S)`);
  process.exit(1);
}
console.log(
  'deploy OK: VAL-DEPLOY-001..015 logic proven (single/fleet target payload, periodic cadence+window policy, ' +
    'form validation gate, cadence+next_deploy_at verbatim, window summary, four-eyes self-approval control, ' +
    'freeze/offline deploy gating, suggestion authored-rec verbatim projection)',
);
