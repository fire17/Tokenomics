// CI render proof for VAL-SPA-APPROVALS-INBOX-001, run on the REAL
// ApprovalsView module under node with the minimal DOM shim (domshim.ts).
// Compiled + executed by cmd/tokenomicsd/spa_approvals_test.go; any failed
// assertion exits non-zero.
//
// Contract Evidence clause (dossier .deify/revamp-A3-spa-functional.md:20
// "Approvals fragmented" + :34 quick-win 2 "unify ApprovalsInbox"):
//   1. The SINGLE inbox aggregates pending approvals originating from
//      DIFFERENT flows — configs org-default (org-default-set), fleet deploy
//      (deploy), break-glass (freeze), release publish (release), fleet-wide
//      assignment (assignment) — all in one rendered surface; resolved
//      approvals are excluded.
//   2. Every row exposes co-sign (data-approve-btn) AND reject
//      (data-reject-btn), and both actions hit the ONE unified client
//      (api.ts listApprovals/approveApproval/rejectApproval — the
//      config/api.ts duplicate pair is gone; see the Go-side source guard).
//   3. Each approval's expiry/freshness state renders: live countdown with
//      urgency steps (normal/soon/imminent), a terminal expired state that
//      disables both actions, absent expires_at = no-expiry (migration-safe),
//      and a raced co-sign 409 surfaces the expired note inline
//      (ties VAL-APPROVAL-EXPIRY-001).
import { byAttr, DomElement, findAll, flush, textContent } from './domshim.js';
import { h, render } from 'preact';
import { sessionState } from '../src/session.jsx';
import { t } from '../src/i18n.js';
import { ApprovalsView } from '../src/views/approvals.js';

let failures = 0;
function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    failures++;
  } else {
    console.log('ok: ' + msg);
  }
}

const g = globalThis as Record<string, unknown>;

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

// ---- fixture: one /approvals feed carrying approvals seeded by FIVE distinct
// server flows (kind strings are the real store ops — internal/store/store.go
// OpOrgDefaultSet/OpDeploy/OpFreeze/OpRelease/OpAssign), plus one already
// resolved approval that must NOT render.
const nowMs = Date.now();
const iso = (deltaMs: number) => new Date(nowMs + deltaMs).toISOString();
const feed = [
  // configs flow (PUT /v1/configs/{id}/default), far deadline → normal urgency.
  { id: 'ap-cfg', kind: 'org-default-set', target: '*', approved_by: 'bob', state: 'pending', created_at: iso(-60_000), expires_at: iso(24 * 3_600_000) },
  // deploy flow, deadline in 90s → imminent urgency.
  { id: 'ap-dep', kind: 'deploy', target: '*', approved_by: 'bob', state: 'pending', created_at: iso(-60_000), expires_at: iso(90_000) },
  // break-glass freeze REQUESTED BY the signed-in admin → self co-sign guard.
  { id: 'ap-frz', kind: 'freeze', target: '*', approved_by: 'alice', state: 'pending', created_at: iso(-60_000), expires_at: iso(24 * 3_600_000) },
  // release-publish flow, deadline already passed → terminal expired state.
  { id: 'ap-rel', kind: 'release', target: '*', approved_by: 'bob', state: 'pending', created_at: iso(-7_200_000), expires_at: iso(-3_600_000) },
  // fleet-wide assignment flow, NO expires_at → migration-safe "no expiry".
  { id: 'ap-asn', kind: 'assignment', target: '*', approved_by: 'bob', state: 'pending', created_at: iso(-60_000) },
  // already co-signed — excluded from the pending inbox.
  { id: 'ap-done', kind: 'deploy', target: '*', approved_by: 'bob', approved2_by: 'carol', state: 'approved', created_at: iso(-60_000) },
];

type Call = { method: string; url: string };
const calls: Call[] = [];
const count = (method: string, urlPart: string) =>
  calls.filter((c) => c.method === method && c.url.includes(urlPart)).length;

g.fetch = (url: unknown, opts?: { method?: string }) => {
  const u = String(url);
  const method = (opts?.method || 'GET').toUpperCase();
  calls.push({ method, url: u });
  // A co-sign that races past the deadline: server refuses with 409.
  if (method === 'POST' && u.includes('/approvals/ap-dep/approve'))
    return Promise.resolve(json({ error: 'approval expired' }, 409));
  if (method === 'POST' && u.includes('/approvals/ap-asn/reject')) return Promise.resolve(json({}, 200));
  if (method === 'GET' && u.includes('/approvals')) return Promise.resolve(json({ approvals: feed }));
  return Promise.resolve(json({}, 404));
};

// Signed-in approver; ap-frz is alice's own request.
sessionState.value = { sub: 'alice', role: 'admin', capabilities: ['approve'] };

const root = new DomElement('body');
render(h(ApprovalsView as () => unknown, null), root as unknown as Element);
await flush(40);

const row = (id: string) => findAll(root, (el) => el.attributes['data-approval-id'] === id)[0] || null;
const approveBtn = (id: string) => findAll(root, (el) => el.attributes['data-approve-btn'] === id)[0] || null;
const rejectBtn = (id: string) => findAll(root, (el) => el.attributes['data-reject-btn'] === id)[0] || null;
const expiryChip = (id: string) => {
  const r = row(id);
  return r ? findAll(r, (el) => 'data-approval-expires' in el.attributes)[0] || null : null;
};

// ---- 1. ONE inbox aggregates every flow's pending approvals -----------------

const inbox = byAttr(root, 'data-view');
assert(!!inbox && inbox.attributes['data-view'] === 'approvals', 'the ApprovalsInbox view renders');
for (const id of ['ap-cfg', 'ap-dep', 'ap-frz', 'ap-rel', 'ap-asn']) {
  assert(!!row(id), `inbox aggregates ${id} (flow: ${feed.find((a) => a.id === id)?.kind})`);
}
const kinds = new Set(
  findAll(root, (el) => 'data-approval-id' in el.attributes).map(
    (el) => feed.find((a) => a.id === el.attributes['data-approval-id'])?.kind,
  ),
);
assert(kinds.size === 5, `five DISTINCT source flows share the one inbox (got ${[...kinds].join(',')})`);
assert(!row('ap-done'), 'a resolved approval is excluded from the pending inbox');
assert(textContent(root).includes('(5)'), 'the heading counts the 5 pending approvals');

// ---- 2. co-sign AND reject on every row -------------------------------------

for (const id of ['ap-cfg', 'ap-dep', 'ap-frz', 'ap-rel', 'ap-asn']) {
  assert(!!approveBtn(id), `${id} exposes a co-sign control`);
  assert(!!rejectBtn(id), `${id} exposes a reject control`);
}
// Self co-sign is disabled with a stated reason; reject stays available.
const frzApprove = approveBtn('ap-frz');
assert(!!frzApprove && 'disabled' in frzApprove.attributes, 'SELF co-sign (ap-frz) is disabled');
assert(!!frzApprove && frzApprove.attributes['title'] === t('approvals.self'), 'the self guard states its reason');
const frzReject = rejectBtn('ap-frz');
assert(!!frzReject && !('disabled' in frzReject.attributes), 'reject of an own request stays enabled');

// ---- 3. expiry/freshness state per approval ---------------------------------

const cfgChip = expiryChip('ap-cfg');
assert(!!cfgChip && cfgChip.attributes['data-urgency'] === 'normal', 'far deadline renders a NORMAL countdown');
assert(
  !!cfgChip && textContent(cfgChip).startsWith('expires in'),
  `the countdown states the remaining window (got "${cfgChip ? textContent(cfgChip) : ''}")`,
);
const depChip = expiryChip('ap-dep');
assert(!!depChip && depChip.attributes['data-urgency'] === 'imminent', 'a 90s deadline renders IMMINENT urgency');

const relRow = row('ap-rel');
assert(!!relRow && relRow.attributes['data-expired'] === '1', 'a lapsed approval is marked expired');
const relChip = expiryChip('ap-rel');
assert(!!relChip && relChip.attributes['data-urgency'] === 'expired', 'the lapsed chip states the expired state');
const relApprove = approveBtn('ap-rel');
const relReject = rejectBtn('ap-rel');
assert(!!relApprove && 'disabled' in relApprove.attributes, 'expired: co-sign is disabled');
assert(!!relReject && 'disabled' in relReject.attributes, 'expired: reject is disabled');

assert(!expiryChip('ap-asn'), 'absent expires_at renders NO expiry chip (migration-safe no-expiry)');
const asnRow = row('ap-asn');
assert(!!asnRow && asnRow.attributes['data-expired'] === '0', 'absent expires_at never counts as expired');

// ---- 4. the actions drive the ONE unified client ----------------------------

rejectBtn('ap-asn')?.dispatch('click');
await flush(40);
assert(count('POST', '/approvals/ap-asn/reject') === 1, 'reject fires POST /approvals/{id}/reject exactly once');

approveBtn('ap-dep')?.dispatch('click');
await flush(40);
assert(count('POST', '/approvals/ap-dep/approve') === 1, 'co-sign fires POST /approvals/{id}/approve exactly once');
// The raced co-sign's 409 surfaces the freshness failure inline.
const note = byAttr(root, 'data-approvals-note');
assert(!!note && textContent(note) === t('approvals.expired_note'), 'a co-sign 409 surfaces the expired note inline');

render(null, root as unknown as Element);
console.log(failures === 0 ? 'PASS approvals_check' : `${failures} FAILURES`);
process.exit(failures === 0 ? 0 : 1);
