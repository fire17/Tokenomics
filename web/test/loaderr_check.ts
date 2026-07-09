// CI render proof for VAL-SPA-LOADERR-001, run on the REAL production view
// modules under node with a minimal DOM shim (domshim.ts). Compiled + executed
// by cmd/tokenomicsd/spa_loaderr_test.go; any failed assertion exits non-zero.
//
// Asserted behaviors (the contract's Evidence clause):
//   1. Declared loading states actually RENDER during a pending fetch:
//      suggestions (data-suggestions-loading), deploy (data-deploy-loading),
//      home (data-home-loading), configs (data-configs-loading).
//   2. An injected fetch error renders the shared <LoadError> + a working Retry
//      affordance — a distinct error state, never a false-empty (usage view).
//   3. A thrown view is caught by <ErrorBoundary> and shows a recoverable
//      fallback (reload action) instead of blanking the app.
import { DomElement, byAttr, findAll, flush, textContent } from './domshim.js';
import { h, render } from 'preact';
import { ErrorBoundary } from '../src/components/errorboundary.js';
import { LoadError } from '../src/components/loaderror.js';
import { SuggestionsView } from '../src/views/suggestions.js';
import { DeployView } from '../src/views/deploy.js';
import { HomeView } from '../src/views/home.js';
import { ConfigsView } from '../src/views/configs.js';
import { UsageView } from '../src/views/usage.js';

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
const pendingFetch = () => new Promise<never>(() => {}); // a fetch that never settles

function mount(vnode: ReturnType<typeof h>): DomElement {
  const root = new DomElement('body');
  render(vnode, root as unknown as Element);
  return root;
}

// ---- 1. ErrorBoundary: a thrown view cannot blank the app ------------------

function Bomb(): never {
  throw new Error('eager-view throw');
}

{
  let threw = false;
  let root: DomElement | null = null;
  try {
    root = mount(h(ErrorBoundary, null, h(Bomb, null)));
  } catch {
    threw = true;
  }
  assert(!threw, 'ErrorBoundary contains a render throw (render() itself does not propagate)');
  await flush(); // the boundary re-renders its fallback on the deferred queue
  const fallback = root && byAttr(root, 'data-error-boundary');
  assert(!!fallback, 'ErrorBoundary renders its fallback card (data-error-boundary)');
  const reload =
    root && findAll(root, (el) => el.attributes['data-action'] === 'error-reload')[0];
  assert(!!reload, 'ErrorBoundary fallback offers a recoverable reload action');
}

// ---- 2. Shared <LoadError>: message + retry affordance ----------------------

{
  let retried = 0;
  const root = mount(h(LoadError, { message: 'injected failure', onRetry: () => retried++ }));
  const box = byAttr(root, 'data-load-error');
  assert(!!box, '<LoadError> renders its error surface (data-load-error)');
  assert(textContent(root).includes('injected failure'), '<LoadError> shows the error message');
  const btn = findAll(root, (el) => el.attributes['data-action'] === 'retry')[0];
  assert(!!btn, '<LoadError> renders a Retry button');
  btn?.dispatch('click');
  assert(retried === 1, 'Retry click invokes the view-supplied onRetry');
}

// ---- 3. Loading states render during a pending fetch ------------------------

g.fetch = pendingFetch;

for (const [name, view, marker] of [
  ['suggestions', SuggestionsView, 'data-suggestions-loading'],
  ['deploy', DeployView, 'data-deploy-loading'],
  ['home', HomeView, 'data-home-loading'],
  ['configs', ConfigsView, 'data-configs-loading'],
] as const) {
  const root = mount(h(view as () => unknown, null));
  await flush();
  assert(!!byAttr(root, marker), `${name}: loading state renders while the fetch is pending (${marker})`);
  render(null, root as unknown as Element); // unmount → release SSE refs/timers
}

// ---- 4. Fetch error → <LoadError>+retry, NOT a false-empty (usage view) -----

let usageCalls = 0;
g.fetch = () => {
  usageCalls++;
  return Promise.reject(new TypeError('injected network failure'));
};

{
  const root = mount(h(UsageView as () => unknown, null));
  await flush();
  const errBox = byAttr(root, 'data-load-error');
  assert(!!errBox, 'usage: an injected fetch error renders the shared <LoadError>');
  assert(
    !byAttr(root, 'data-panel'),
    'usage: the error state is distinct — no data panels render as if empty',
  );
  assert(textContent(root).length > 0, 'usage: the errored view is not blank');

  // The retry affordance re-issues the fetch; with the network healed the real
  // data renders and the error surface clears.
  const before = usageCalls;
  g.fetch = (url: unknown) => {
    usageCalls++;
    const u = String(url);
    const body = u.includes('/fleet/usage')
      ? {
          total_tokens: 1234,
          cost: { amount: 5.67, currency: 'USD' },
          by_model: [],
          top_consumers: [],
        }
      : { buckets: [], total: 0 };
    return Promise.resolve(
      new Response(JSON.stringify(body), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );
  };
  const retryBtns = findAll(root, (el) => el.attributes['data-action'] === 'retry');
  assert(retryBtns.length > 0, 'usage: the error state offers a Retry button');
  retryBtns.forEach((b) => b.dispatch('click'));
  await flush(40);
  assert(usageCalls > before, 'usage: Retry re-issues the fetch');
  assert(!byAttr(root, 'data-load-error'), 'usage: <LoadError> clears after a successful retry');
  assert(
    !!findAll(root, (el) => 'data-fleet-total-tokens' in el.attributes)[0],
    'usage: real data renders after the retry (hero total-tokens)',
  );
  render(null, root as unknown as Element);
}

console.log(failures === 0 ? 'PASS loaderr_check' : `${failures} FAILURES`);
process.exit(failures === 0 ? 0 : 1);
