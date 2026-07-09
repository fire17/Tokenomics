// CI render proof for VAL-SPA-CONFIRM-001, run on the REAL production view
// modules under node with the minimal DOM shim (domshim.ts). Compiled + executed
// by cmd/tokenomicsd/spa_confirm_test.go; any failed assertion exits non-zero.
//
// Asserted behaviors (the contract's Evidence clause):
//   1. Each destructive control opens a ConfirmDialog BEFORE invoking its
//      endpoint — enroll revoke (DELETE /v1/enroll/token/{id}), configs
//      set-default (PUT /v1/configs/{id}/default) / clear-default
//      (DELETE /v1/configs/default), suggestions accept
//      (POST /v1/suggestions/{id}/accept). Cancel and Esc (focus-trap) leave
//      the endpoint un-invoked; Confirm fires it exactly once.
//   2. Self co-sign is DISABLED with a stated reason (title), a distinct
//      approver's control is enabled, and a server 403 on co-sign surfaces
//      inline (data-config-notice) — the deploy.tsx FourEyesApproval pattern.
//   3. The enroll one-time secret exposes a copy affordance (clipboard write +
//      "Copied" feedback) and a persistent shown-once callout.
import { DomElement, byAttr, findAll, flush, textContent } from './domshim.js';
import { h, render } from 'preact';
import { sessionState } from '../src/session.jsx';
import { t } from '../src/i18n.js';
import { configNotice } from '../src/config/store.js';
import { EnrollView } from '../src/views/enroll.js';
import { SuggestionsView } from '../src/views/suggestions.js';
import { ConfigsView } from '../src/views/configs.js';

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

// ---- fetch fixture: records every call so "confirm BEFORE endpoint" is provable
type Call = { method: string; url: string };
const calls: Call[] = [];
function count(method: string, urlPart: string): number {
  return calls.filter((c) => c.method === method && c.url.includes(urlPart)).length;
}
function json(body: unknown, status = 200): Response {
  if (status === 204) return new Response(null, { status });
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

const mintBody = {
  id: 'tok-mint',
  name: 'onboarding',
  token: 'ONE-TIME-SECRET-42',
  expires_at: '2026-07-10T00:00:00Z',
  install_cmd: 'tokenomics agent enroll --token ONE-TIME-SECRET-42',
};

g.fetch = (url: unknown, opts?: { method?: string }) => {
  const u = String(url);
  const method = (opts?.method || 'GET').toUpperCase();
  calls.push({ method, url: u });
  if (method === 'GET' && u.includes('/enroll/pending'))
    return Promise.resolve(
      json({
        pending: [
          {
            id: 'tok-1',
            note: 'laptop',
            created_by: 'alice',
            created_at: '2026-07-09T00:00:00Z',
            expires_at: '2026-07-10T00:00:00Z',
          },
        ],
      }),
    );
  if (method === 'POST' && u.includes('/enroll/token')) return Promise.resolve(json(mintBody, 200));
  if (method === 'DELETE' && u.includes('/enroll/token/tok-1')) return Promise.resolve(json(null, 204));
  if (method === 'GET' && u.includes('/suggestions'))
    return Promise.resolve(
      json({
        suggestions: [
          {
            id: 's-1',
            thread_id: 'th-1',
            state: 'pending',
            rec: { name: 'Prompt caching', url: '', multiplier: 1.2, description: 'cache it' },
          },
        ],
      }),
    );
  if (method === 'POST' && u.includes('/suggestions/s-1/accept')) return Promise.resolve(json({}, 200));
  if (method === 'GET' && u.includes('/openapi.json')) return Promise.resolve(json({}, 200));
  if (method === 'GET' && u.includes('/configs'))
    return Promise.resolve(
      json({
        config_revs: [
          {
            id: 'rev-hash-1',
            config_id: 'cfg-1',
            rev: 'rev-1',
            name: 'baseline',
            policy: {},
            is_org_default: false,
            created_at: '2026-07-09T00:00:00Z',
          },
        ],
        org_default_id: '',
        org_default: { set: false },
      }),
    );
  if (method === 'GET' && u.includes('/approvals'))
    return Promise.resolve(
      json({
        approvals: [
          { id: 'ap-1', kind: 'set_org_default', approved_by: 'alice', state: 'pending' },
          { id: 'ap-2', kind: 'set_org_default', approved_by: 'bob', state: 'pending' },
        ],
      }),
    );
  if (method === 'PUT' && u.includes('/configs/cfg-1/default'))
    return Promise.resolve(json({ approval_id: 'ap-3', op: 'set_org_default', pending: true }, 202));
  if (method === 'DELETE' && u.includes('/configs/default'))
    return Promise.resolve(json({ approval_id: 'ap-4', op: 'clear_org_default', pending: true }, 202));
  if (method === 'POST' && u.includes('/approvals/ap-2/approve'))
    return Promise.resolve(json({ error: 'distinct approver required' }, 403));
  return Promise.resolve(json({}, 404));
};

// clipboard shim: records what the copy affordance writes.
const clipboardWrites: string[] = [];
Object.defineProperty(globalThis, 'navigator', {
  value: { clipboard: { writeText: async (s: string) => void clipboardWrites.push(s) } },
  configurable: true,
});

// Signed-in principal: alice holds the caps the gated views need.
sessionState.value = {
  sub: 'alice',
  role: 'admin',
  capabilities: ['manage_admins', 'config_write', 'approve'],
};

const clickByAction = (root: DomElement, action: string, i = 0) => {
  const els = findAll(root, (el) => el.attributes['data-action'] === action);
  els[i]?.dispatch('click');
  return els[i] || null;
};

// ---- 1. Enroll: revoke confirms before DELETE; Esc + Cancel abort -----------

{
  const root = mount(h(EnrollView as () => unknown, null));
  await flush();
  assert(!!byAttr(root, 'data-pending-token'), 'enroll: pending token row renders');

  // Esc (focus-trap) closes without firing.
  clickByAction(root, 'revoke-token');
  await flush();
  let dlg = byAttr(root, 'data-confirm-dialog');
  assert(!!dlg, 'enroll: revoke click opens the ConfirmDialog');
  assert(count('DELETE', '/enroll/token/') === 0, 'enroll: NO DELETE fired before confirm');
  const active = (g.document as { activeElement: DomElement | null }).activeElement;
  assert(!!active && !!dlg && findAll(dlg, (el) => el === active).length > 0,
    'enroll: focus-trap moved focus into the dialog on open');
  dlg?.dispatch('keydown', { key: 'Escape' });
  await flush();
  assert(!byAttr(root, 'data-confirm-dialog'), 'enroll: Esc closes the dialog (focus-trap onClose)');
  assert(count('DELETE', '/enroll/token/') === 0, 'enroll: Esc leaves the endpoint un-invoked');

  // Cancel closes without firing.
  clickByAction(root, 'revoke-token');
  await flush();
  byAttr(root, 'data-confirm-cancel')?.dispatch('click');
  await flush();
  assert(!byAttr(root, 'data-confirm-dialog'), 'enroll: Cancel closes the dialog');
  assert(count('DELETE', '/enroll/token/') === 0, 'enroll: Cancel leaves the endpoint un-invoked');

  // Confirm fires the DELETE exactly once and the row goes away.
  clickByAction(root, 'revoke-token');
  await flush();
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush();
  assert(count('DELETE', '/enroll/token/tok-1') === 1, 'enroll: Confirm fires DELETE exactly once');
  assert(!byAttr(root, 'data-pending-token'), 'enroll: revoked row removed after 204');

  // One-time secret: shown-once callout + working copy affordance.
  clickByAction(root, 'mint-enroll-token');
  await flush();
  const callout = byAttr(root, 'data-enroll-callout');
  assert(!!callout, 'enroll: shown-once callout renders with the minted secret');
  assert(
    !!callout && textContent(callout).includes(t('enroll.shown_once')),
    'enroll: callout states the secret is shown once',
  );
  const tokenEl = byAttr(root, 'data-enroll-token');
  assert(!!tokenEl && textContent(tokenEl) === mintBody.token, 'enroll: the one-time token renders');
  const copyBtn = clickByAction(root, 'copy-token');
  assert(!!copyBtn, 'enroll: the secret exposes a copy affordance');
  await flush();
  assert(clipboardWrites.includes(mintBody.token), 'enroll: copy writes the secret to the clipboard');
  assert(
    !!copyBtn && textContent(copyBtn).includes(t('enroll.copied')),
    'enroll: copy feedback ("Copied") renders after the click',
  );
  render(null, root as unknown as Element);
}

// ---- 2. Suggestions: accept confirms before POST ----------------------------

{
  const root = mount(h(SuggestionsView as () => unknown, null));
  await flush();
  const acceptBtn = findAll(root, (el) => 'data-accept-btn' in el.attributes)[0];
  assert(!!acceptBtn, 'suggestions: pending suggestion renders an Accept control');
  acceptBtn?.dispatch('click');
  await flush();
  assert(!!byAttr(root, 'data-confirm-dialog'), 'suggestions: Accept opens the ConfirmDialog');
  assert(count('POST', '/suggestions/s-1/accept') === 0, 'suggestions: NO accept POST before confirm');
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush();
  assert(count('POST', '/suggestions/s-1/accept') === 1, 'suggestions: Confirm fires the accept POST once');
  render(null, root as unknown as Element);
}

// ---- 3. Configs: set/clear default confirm first; co-sign self-guard --------

{
  configNotice.value = '';
  const root = mount(h(ConfigsView as () => unknown, null));
  await flush(40);

  // Pick a rev in the assign wizard.
  const sel = byAttr(root, 'data-assign-select');
  assert(!!sel, 'configs: assign wizard renders its rev selector');
  if (sel) {
    (sel as unknown as { value: string }).value = 'cfg-1|rev-1';
    sel.dispatch('change');
  }
  await flush();

  // set-default: confirm gate ahead of the PUT.
  const setBtn = findAll(root, (el) => el.attributes['data-action'] === 'set-org-default')[0];
  assert(!!setBtn && !('disabled' in setBtn.attributes), 'configs: set-default enabled once a rev is chosen');
  setBtn?.dispatch('click');
  await flush();
  const setDlg = byAttr(root, 'data-confirm-dialog');
  assert(!!setDlg, 'configs: set-default opens the ConfirmDialog');
  assert(
    !!setDlg && textContent(setDlg).includes(t('configs.set-default-confirm-title')),
    'configs: the set-default dialog states what it is confirming',
  );
  assert(count('PUT', '/configs/cfg-1/default') === 0, 'configs: NO set-default PUT before confirm');
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush();
  assert(count('PUT', '/configs/cfg-1/default') === 1, 'configs: Confirm fires the set-default PUT once');
  assert(
    textContent(byAttr(root, 'data-config-notice') || root).includes('ap-3'),
    'configs: the queued four-eyes approval id surfaces inline',
  );

  // clear-default: confirm gate ahead of the DELETE.
  clickByAction(root, 'clear-org-default');
  await flush();
  assert(!!byAttr(root, 'data-confirm-dialog'), 'configs: clear-default opens the ConfirmDialog');
  assert(count('DELETE', '/configs/default') === 0, 'configs: NO clear-default DELETE before confirm');
  byAttr(root, 'data-confirm-ok')?.dispatch('click');
  await flush();
  assert(count('DELETE', '/configs/default') === 1, 'configs: Confirm fires the clear-default DELETE once');

  // Co-sign self-guard: alice's own approval is disabled with a stated reason;
  // bob's is enabled.
  const mineLi = findAll(root, (el) => el.attributes['data-approval'] === 'ap-1')[0];
  const otherLi = findAll(root, (el) => el.attributes['data-approval'] === 'ap-2')[0];
  const mineBtn = mineLi && findAll(mineLi, (el) => el.attributes['data-action'] === 'approve')[0];
  const otherBtn = otherLi && findAll(otherLi, (el) => el.attributes['data-action'] === 'approve')[0];
  assert(!!mineBtn && 'disabled' in mineBtn.attributes, 'configs: SELF co-sign control is disabled');
  assert(
    !!mineBtn && mineBtn.attributes['title'] === t('configs.self-approval'),
    'configs: the self co-sign guard states its reason (title)',
  );
  assert(!!otherBtn && !('disabled' in otherBtn.attributes), "configs: a DISTINCT approver's co-sign stays enabled");

  // Co-sign error surfaces inline: the server 403 lands in data-config-notice.
  configNotice.value = '';
  otherBtn?.dispatch('click');
  await flush(40);
  assert(count('POST', '/approvals/ap-2/approve') === 1, 'configs: co-sign fires the approve POST');
  assert(
    textContent(byAttr(root, 'data-config-notice') || root).includes(t('configs.self-approval')),
    'configs: a co-sign 403 surfaces inline (data-config-notice)',
  );
  render(null, root as unknown as Element);
}

console.log(failures === 0 ? 'PASS confirm_check' : `${failures} FAILURES`);
process.exit(failures === 0 ? 0 : 1);
