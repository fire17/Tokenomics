// CI render proof for VAL-SPA-FREEWINS-001, run on the REAL production view
// modules under node with the minimal DOM shim (domshim.ts). Compiled + executed
// by cmd/tokenomicsd/spa_freewins_test.go; any failed assertion exits non-zero.
//
// Asserted behaviors (the contract's Evidence clause) — the four free-win
// controls wired by revamp B2 (dossier revamp-A3-spa-functional.md G1-G4):
//   G1 config rollback   (POST /v1/configs/{id}/rollback, configs.tsx)
//   G2 device revoke     (POST /v1/devs/{id}/revoke, detail.tsx offboard)
//   G3 consent revoke    (POST /v1/consent action:"revoke", detail.tsx)
//   G4 break-glass       (POST /v1/auth/break-glass, components/breakglass.tsx)
// Each destructive control opens a ConfirmDialog BEFORE its endpoint is invoked
// (Cancel aborts without firing; Confirm fires exactly once), success AND error
// outcomes surface in the UI, and a successful break-glass exercises the session
// flag path (Session.break_glass, session.tsx) via the /v1/me re-read.
import { DomElement, byAttr, findAll, flush, textContent } from './domshim.js';
import { h, render } from 'preact';
import { sessionState } from '../src/session.jsx';
import { t } from '../src/i18n.js';
import { configNotice } from '../src/config/store.js';
import { ConfigsView } from '../src/views/configs.js';
import { DevDetailView } from '../src/views/detail.js';
import { BreakGlassPanel } from '../src/components/breakglass.js';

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

function mount(vnode: ReturnType<typeof h>): DomElement {
  const root = new DomElement('body');
  render(vnode, root as unknown as Element);
  return root;
}

// ---- fetch fixture: records method+url+body so "confirm BEFORE endpoint" and
// the request payloads are provable. Mutation endpoints are scripted per-call
// (success/error legs) via counters.
type Call = { method: string; url: string; body: string };
const calls: Call[] = [];
function count(method: string, urlPart: string): number {
  return calls.filter((c) => c.method === method && c.url.includes(urlPart)).length;
}
function lastCall(method: string, urlPart: string): Call | null {
  const m = calls.filter((c) => c.method === method && c.url.includes(urlPart));
  return m[m.length - 1] || null;
}
function json(body: unknown, status = 200): Response {
  if (status === 204) return new Response(null, { status });
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

g.fetch = (url: unknown, opts?: { method?: string; body?: string }) => {
  const u = String(url);
  const method = (opts?.method || 'GET').toUpperCase();
  calls.push({ method, url: u, body: String(opts?.body || '') });

  // ---- configs view reads
  if (method === 'GET' && u.includes('/configs'))
    return Promise.resolve(
      json({
        config_revs: [
          {
            id: 'rev-hash-def',
            config_id: 'cfg-1',
            rev: 'rev-default-aaaa',
            name: 'baseline',
            policy: {},
            is_org_default: true,
            created_at: '2026-07-09T00:00:00Z',
          },
          {
            id: 'rev-hash-old',
            config_id: 'cfg-1',
            rev: 'rev-older-bbbb',
            name: 'baseline',
            policy: {},
            is_org_default: false,
            created_at: '2026-07-08T00:00:00Z',
          },
        ],
        org_default_id: 'rev-hash-def',
        org_default: { set: true },
      }),
    );
  if (method === 'GET' && u.includes('/approvals')) return Promise.resolve(json({ approvals: [] }));
  if (method === 'GET' && u.includes('/openapi.json')) return Promise.resolve(json({}, 200));

  // G1 rollback: 1st call succeeds (3 devices re-issued), 2nd fails 409.
  if (method === 'POST' && u.includes('/configs/cfg-1/rollback'))
    return Promise.resolve(
      count('POST', '/configs/cfg-1/rollback') <= 1
        ? json({ config_id: 'cfg-1', rev: 'rev-older-bbbb', reissued: 3 }, 200)
        : json({ error: 'rev is already the org default' }, 409),
    );

  // ---- detail view reads
  if (method === 'GET' && u.includes('/inventory/dev-1'))
    return Promise.resolve(json({ dev_id: 'dev-1', scopes: ['skills.list', 'usage'], fields: {} }));
  if (method === 'GET' && u.includes('/devs/dev-1/skills')) return Promise.resolve(json({ skills: [] }));

  // G2 device revoke: 1st call fails 500 (error leg), 2nd succeeds.
  if (method === 'POST' && u.includes('/devs/dev-1/revoke'))
    return Promise.resolve(
      count('POST', '/devs/dev-1/revoke') <= 1 ? json({ error: 'store unavailable' }, 500) : json({}, 200),
    );

  // G3 consent revoke.
  if (method === 'POST' && u.includes('/consent')) return Promise.resolve(json({}, 200));

  // G4 break-glass: 1st credential rejected 401, 2nd accepted.
  if (method === 'POST' && u.includes('/auth/break-glass'))
    return Promise.resolve(count('POST', '/auth/break-glass') <= 1 ? json({ error: 'bad credential' }, 401) : json({}, 200));
  if (method === 'GET' && u.includes('/me'))
    return Promise.resolve(
      json({
        sub: 'emergency-operator',
        role: 'admin',
        capabilities: ['manage_admins'],
        csrf_token: 'csrf-emergency',
        break_glass: true,
      }),
    );

  return Promise.resolve(json({}, 404));
};

// Signed-in principal for the admin views: alice holds deploy (rollback),
// manage_admins (offboard) and manage_consent (consent chips). message_dev is
// deliberately absent so the detail chat panel (own fixture surface) stays out.
sessionState.value = {
  sub: 'alice',
  role: 'admin',
  capabilities: ['deploy', 'config_write', 'approve', 'manage_admins', 'manage_consent'],
};

const clickByAction = (root: DomElement, action: string, i = 0) => {
  const els = findAll(root, (el) => el.attributes['data-action'] === action);
  els[i]?.dispatch('click');
  return els[i] || null;
};

// ---- G1: config rollback — confirm gate, success + error surface -------------

{
  configNotice.value = '';
  const root = mount(h(ConfigsView as () => unknown, null));
  await flush(40);

  // The rollback control renders ONLY on a non-default rev (CapDeploy).
  const rbBtns = findAll(root, (el) => el.attributes['data-action'] === 'rollback-config');
  assert(rbBtns.length === 1, 'rollback: exactly the non-default rev offers a Rollback control');

  // Cancel: no POST.
  clickByAction(root, 'rollback-config');
  await flush();
  const dlg = byAttr(root, 'data-confirm-dialog');
  assert(!!dlg, 'rollback: click opens the ConfirmDialog');
  assert(
    !!dlg && textContent(dlg).includes(t('configs.rollback-confirm-title')),
    'rollback: the dialog states what it is confirming',
  );
  assert(count('POST', '/rollback') === 0, 'rollback: NO POST before confirm');
  byAttr(root, 'data-confirm-cancel')?.dispatch('click');
  await flush();
  assert(!byAttr(root, 'data-confirm-dialog'), 'rollback: Cancel closes the dialog');
  assert(count('POST', '/rollback') === 0, 'rollback: Cancel leaves the endpoint un-invoked');

  // Confirm: fires POST /v1/configs/{id}/rollback exactly once; success surfaces.
  clickByAction(root, 'rollback-config');
  await flush();
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush(40);
  assert(count('POST', '/configs/cfg-1/rollback') === 1, 'rollback: Confirm fires the rollback POST exactly once');
  assert(
    (lastCall('POST', '/configs/cfg-1/rollback')?.body || '').includes('rev-older-bbbb'),
    'rollback: the POST carries the target rev',
  );
  const notice = () => textContent(byAttr(root, 'data-config-notice') || root);
  assert(
    notice().includes('rolled back to') && notice().includes('3 device(s) re-issued'),
    'rollback: success (rev + re-issued count) surfaces inline',
  );

  // Error leg: server 409 surfaces inline, never silent.
  clickByAction(root, 'rollback-config');
  await flush();
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush(40);
  assert(count('POST', '/configs/cfg-1/rollback') === 2, 'rollback: second Confirm fires again');
  // Copy-agnostic on purpose (the notice copy is i18n'd and the raw server
  // error deliberately stays OUT of the DOM): the success text must be
  // replaced by a non-empty failure notice.
  assert(
    notice().trim() !== '' && !notice().includes('rolled back to'),
    'rollback: a server error surfaces inline (success notice replaced)',
  );
  render(null, root as unknown as Element);
}

// ---- G2: device revoke (offboard) — confirm gate, error THEN success ---------

{
  const root = mount(h(DevDetailView as (p: { devId: string }) => unknown, { devId: 'dev-1' }));
  await flush(40);

  // Cancel: no POST.
  clickByAction(root, 'offboard-dev');
  await flush();
  let dlg = byAttr(root, 'data-confirm-dialog');
  assert(!!dlg, 'offboard: click opens the ConfirmDialog');
  assert(
    !!dlg && textContent(dlg).includes(t('detail.offboard-confirm-title')),
    'offboard: the dialog states what it is confirming',
  );
  assert(count('POST', '/devs/dev-1/revoke') === 0, 'offboard: NO POST before confirm');
  byAttr(root, 'data-confirm-cancel')?.dispatch('click');
  await flush();
  assert(count('POST', '/devs/dev-1/revoke') === 0, 'offboard: Cancel leaves the endpoint un-invoked');

  // Error leg (fixture 500): failure surfaces in the action note.
  clickByAction(root, 'offboard-dev');
  await flush();
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush(40);
  assert(count('POST', '/devs/dev-1/revoke') === 1, 'offboard: Confirm fires the revoke POST exactly once');
  const note = () => textContent(byAttr(root, 'data-detail-action-note') || root);
  assert(
    note().includes(t('detail.action-failed', { status: 500 })),
    'offboard: a server error surfaces in the action note',
  );

  // Success leg: offboard-done surfaces.
  clickByAction(root, 'offboard-dev');
  await flush();
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush(40);
  assert(count('POST', '/devs/dev-1/revoke') === 2, 'offboard: second Confirm fires again');
  assert(note().includes(t('detail.offboard-done')), 'offboard: success surfaces in the action note');

  // ---- G3: consent revoke — confirm gate, payload, success surface ----------
  const usageChip = findAll(root, (el) => el.attributes['data-revoke-scope'] === 'usage')[0];
  assert(!!usageChip, 'consent: each granted scope renders a revoke chip');
  usageChip?.dispatch('click');
  await flush();
  dlg = byAttr(root, 'data-confirm-dialog');
  assert(!!dlg, 'consent: revoke chip opens the ConfirmDialog');
  assert(count('POST', '/consent') === 0, 'consent: NO POST before confirm');
  byAttr(root, 'data-confirm-cancel')?.dispatch('click');
  await flush();
  assert(count('POST', '/consent') === 0, 'consent: Cancel leaves the endpoint un-invoked');

  usageChip?.dispatch('click');
  await flush();
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush(40);
  assert(count('POST', '/consent') === 1, 'consent: Confirm fires POST /v1/consent exactly once');
  const body = lastCall('POST', '/consent')?.body || '';
  assert(
    body.includes('"dev_id":"dev-1"') && body.includes('"scope":"usage"') && body.includes('"action":"revoke"'),
    'consent: the POST carries dev_id + scope + action:"revoke"',
  );
  assert(
    note().includes(t('detail.consent-revoked', { scope: 'usage' })),
    'consent: success surfaces in the action note',
  );
  render(null, root as unknown as Element);
}

// ---- G4: break-glass — confirm gate on EVERY path, error surface, flag flip --

{
  sessionState.value = null; // break-glass is a signed-out surface (login view)
  const root = mount(h(BreakGlassPanel as () => unknown, null));
  await flush();

  clickByAction(root, 'break-glass-open');
  await flush();
  assert(!!byAttr(root, 'data-break-glass'), 'break-glass: the disclosure opens the panel');

  const input = byAttr(root, 'data-break-glass-input');
  const submitBtn = findAll(root, (el) => el.attributes['data-action'] === 'break-glass-submit')[0];
  assert(!!submitBtn && 'disabled' in submitBtn.attributes, 'break-glass: submit is disabled with no credential');

  if (input) {
    (input as unknown as { value: string }).value = 'EMERGENCY-CRED-1';
    input.dispatch('input');
  }
  await flush();

  // Enter path is confirm-gated too (no direct-submit bypass).
  input?.dispatch('keydown', { key: 'Enter' });
  await flush();
  assert(!!byAttr(root, 'data-confirm-dialog'), 'break-glass: Enter opens the ConfirmDialog (no bypass)');
  assert(count('POST', '/auth/break-glass') === 0, 'break-glass: NO POST before confirm (Enter path)');
  byAttr(root, 'data-confirm-cancel')?.dispatch('click');
  await flush();
  assert(count('POST', '/auth/break-glass') === 0, 'break-glass: Cancel leaves the endpoint un-invoked');

  // Button path: confirm, then the 401 error leg surfaces; the flag stays down.
  clickByAction(root, 'break-glass-submit');
  await flush();
  assert(!!byAttr(root, 'data-confirm-dialog'), 'break-glass: submit click opens the ConfirmDialog');
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush(40);
  assert(count('POST', '/auth/break-glass') === 1, 'break-glass: Confirm fires the POST exactly once');
  const errEl = byAttr(root, 'data-break-glass-error');
  assert(!!errEl && textContent(errEl).includes(t('breakglass.failed')), 'break-glass: a 401 surfaces the failure message');
  assert(count('GET', '/me') === 0, 'break-glass: a failed attempt never re-reads /v1/me');
  assert(sessionState.value === null, 'break-glass: the session flag stays down on failure');

  // Success leg: 200 → /v1/me re-read → Session.break_glass flips true
  // (the session.tsx flag path).
  clickByAction(root, 'break-glass-submit');
  await flush();
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush(40);
  assert(count('POST', '/auth/break-glass') === 2, 'break-glass: the retry fires the POST once more');
  assert(count('GET', '/me') === 1, 'break-glass: success re-reads /v1/me (initSession)');
  assert(
    sessionState.value !== null && (sessionState.value as { break_glass?: boolean }).break_glass === true,
    'break-glass: the Session.break_glass flag flips true (session flag path)',
  );
  render(null, root as unknown as Element);
}

console.log(failures === 0 ? 'PASS freewins_check' : `${failures} FAILURES`);
process.exit(failures === 0 ? 0 : 1);
