// CI render proof for VAL-CONFIG-LINTGUARD-001, run on the REAL production view
// module (web/src/views/configs.tsx) under node with the minimal DOM shim
// (domshim.ts). Compiled + executed by cmd/tokenomicsd/spa_lintguard_test.go;
// any failed assertion exits non-zero.
//
// Asserted behaviors (the contract's Evidence clause; dossier
// revamp-A4-design-spec.md R1-6, configs.tsx:130 dirty-guard / :291 block save):
//   1. Save is disabled/blocked while the client lint fails — the button carries
//      the disabled attribute AND a forced click never reaches POST /v1/configs.
//   2. The editing/dirty indicator appears after an edit and clears on save.
//   3. Navigate-away with unsaved edits is guarded: the router navGuard prompts
//      (confirm=false aborts the nav, confirm=true proceeds) and the beforeunload
//      handler preventDefaults while dirty — clean editors pass both unprompted.
import { DomElement, byAttr, findAll, flush, textContent } from './domshim.js';
import { h, render } from 'preact';
import { sessionState } from '../src/session.jsx';
import { lintErrors, editorDirty, configNotice } from '../src/config/store.js';
import { navGuard, navigate, currentRoute } from '../src/router.jsx';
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

// ---- fetch fixture: records method+url+body so "save blocked ⇒ no POST" is
// provable against the wire, not just the attribute.
type Call = { method: string; url: string; body: string };
const calls: Call[] = [];
function count(pred: (c: Call) => boolean): number {
  return calls.filter(pred).length;
}
const saveCount = () =>
  count((c) => c.method === 'POST' && c.url.includes('/configs') && !c.url.includes('/preview'));
const previewCount = () => count((c) => c.method === 'POST' && c.url.includes('/preview'));
function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

// The openapi Policy schema the client lint gates on (version:integer + tools
// required) — served through the same /openapi.json read the view performs.
const policySchema = {
  type: 'object',
  required: ['version', 'tools'],
  properties: {
    version: { type: 'integer' },
    organization: { type: 'string' },
    tools: { type: 'array', items: { type: 'object' } },
  },
};

const previewFixture = {
  schema_version: '1',
  diff: { groups: [] },
  fleet_delta: { schema_version: '1', per_dev: [], aggregate: 0, formula: 'f' },
  affected: 0,
  has_spend: false,
  caveat: 'No consented spend data yet — projection only.',
};

g.fetch = (url: unknown, opts?: { method?: string; body?: string }) => {
  const u = String(url);
  const method = (opts?.method || 'GET').toUpperCase();
  calls.push({ method, url: u, body: String(opts?.body || '') });

  if (method === 'GET' && u.includes('/openapi.json'))
    return Promise.resolve(json({ components: { schemas: { Policy: policySchema } } }));
  if (method === 'GET' && u.includes('/configs'))
    return Promise.resolve(
      json({
        config_revs: [
          {
            id: 'rev-hash-1',
            config_id: 'cfg-1',
            rev: 'rev-aaaa-1111',
            name: 'baseline',
            policy: { version: 2, tools: [] },
            is_org_default: true,
            created_at: '2026-07-09T00:00:00Z',
          },
        ],
        org_default_id: 'rev-hash-1',
      }),
    );
  if (method === 'GET' && u.includes('/approvals')) return Promise.resolve(json({ approvals: [] }));
  if (method === 'POST' && u.includes('/preview')) return Promise.resolve(json(previewFixture));
  if (method === 'POST' && u.includes('/configs'))
    return Promise.resolve(json({ id: 'rev-hash-2', config_id: 'cfg-1', rev: 'rev-bbbb-2222' }, 201));
  return Promise.resolve(json({}, 404));
};

sessionState.value = {
  sub: 'alice',
  role: 'admin',
  capabilities: ['config_write', 'approve', 'deploy'],
};

// Capture the view's beforeunload registration (domshim's window.addEventListener
// is a no-op by default) so the reload/close leg of the guard is provable.
let beforeUnload: ((e: unknown) => void) | null = null;
const win = g.window as Record<string, unknown>;
win.addEventListener = (type: string, fn: (e: unknown) => void) => {
  if (type === 'beforeunload') beforeUnload = fn;
};
win.removeEventListener = (type: string) => {
  if (type === 'beforeunload') beforeUnload = null;
};
let confirmCalls = 0;
let confirmAnswer = false;
win.confirm = () => {
  confirmCalls++;
  return confirmAnswer;
};

function unloadPrevented(): boolean {
  let prevented = false;
  beforeUnload?.({
    preventDefault: () => {
      prevented = true;
    },
    returnValue: 'unset',
  });
  return prevented;
}

const saveBtn = (root: DomElement) =>
  findAll(root, (el) => el.attributes['data-action'] === 'save-config')[0] || null;
const indicator = (root: DomElement) => byAttr(root, 'data-editing-indicator');

// ---- mount + load a rev into the editor --------------------------------------

lintErrors.value = [];
editorDirty.value = false;
configNotice.value = '';
const root = mount(h(ConfigsView as () => unknown, null));
await flush(60);

assert(!!navGuard.value, 'mount installs the router navGuard');
assert(!!beforeUnload, 'mount registers the beforeunload handler');

findAll(root, (el) => el.attributes['data-action'] === 'edit-config')[0]?.dispatch('click');
await flush(320); // let the load-triggered (valid) preview settle
assert(indicator(root) === null, 'loading a rev is not an edit: no dirty indicator');
assert(!('disabled' in (saveBtn(root)?.attributes || {})), 'Save enabled on a lint-clean policy');
assert(navGuard.value!() === true && confirmCalls === 0, 'clean editor: nav passes with NO confirm prompt');
assert(unloadPrevented() === false, 'clean editor: beforeunload not prevented');

// ---- 1+2: lint-failing edit → dirty indicator + Save disabled/blocked --------

const rawTab = findAll(root, (el) => el.attributes['data-tab'] === 'raw')[0];
rawTab?.dispatch('click');
await flush();
const ta = byAttr(root, 'data-raw-json');
assert(!!ta, 'raw tab exposes the JSON textarea');
(ta as unknown as { value: string }).value = '{"version":"not-an-int","tools":[]}';
ta?.dispatch('input');
await flush();

assert(!!indicator(root), 'dirty indicator shows immediately after an edit');
const previewsBefore = previewCount();
await flush(320); // debounce 250ms → client lint fails
assert(lintErrors.value.length > 0, 'client lint flags the type-invalid policy');
assert(!!byAttr(root, 'data-lint-error'), 'the lint failure surfaces in the diff panel');
assert(previewCount() === previewsBefore, 'lint-fail blocks the preview fetch');
assert('disabled' in (saveBtn(root)?.attributes || {}), 'Save is DISABLED while the lint fails');

saveBtn(root)?.dispatch('click'); // force the click past the attribute
await flush(40);
assert(saveCount() === 0, 'a forced click on lint-failing Save never POSTs /v1/configs');

// ---- 3: unsaved-edit guard on navigate-away ----------------------------------

confirmAnswer = false;
const routeBefore = currentRoute.value;
navigate('/fleet');
assert(confirmCalls === 1, 'dirty editor: navigate-away prompts the unsaved-edit confirm');
assert(currentRoute.value === routeBefore, 'declining the confirm ABORTS the navigation');
assert(unloadPrevented() === true, 'dirty editor: beforeunload is prevented (reload/close guard)');

confirmAnswer = true;
navigate('/fleet');
assert(confirmCalls === 2 && currentRoute.value === '/fleet', 'accepting the confirm proceeds with the navigation');
currentRoute.value = routeBefore;

// ---- fix the policy → Save unblocks, saving clears the dirty state -----------

(ta as unknown as { value: string }).value = '{"version":3,"tools":[]}';
ta?.dispatch('input');
await flush(320);
assert(lintErrors.value.length === 0, 'a lint-clean edit clears the lint errors');
assert(!('disabled' in (saveBtn(root)?.attributes || {})), 'Save re-enables once the lint passes');

saveBtn(root)?.dispatch('click');
await flush(40);
assert(saveCount() === 1, 'Save on a lint-clean policy POSTs /v1/configs exactly once');
assert(
  calls.find((c) => c.method === 'POST' && c.url.includes('/configs') && !c.url.includes('/preview'))!.body.includes('"version":3'),
  'the save POST carries the edited policy',
);
assert(textContent(byAttr(root, 'data-config-notice') || root).includes('saved rev'), 'save success surfaces inline');
assert(indicator(root) === null, 'saving clears the dirty indicator');
assert(navGuard.value!() === true && confirmCalls === 2, 'saved editor: nav passes again with NO confirm prompt');
assert(unloadPrevented() === false, 'saved editor: beforeunload no longer prevented');

// ---- unmount removes the guards ----------------------------------------------

render(null, root as unknown as Element);
await flush();
assert(navGuard.value === null, 'unmount uninstalls the navGuard');
assert(beforeUnload === null, 'unmount removes the beforeunload handler');

console.log(failures === 0 ? 'PASS lintguard_check' : `${failures} FAILURES`);
process.exit(failures === 0 ? 0 : 1);
