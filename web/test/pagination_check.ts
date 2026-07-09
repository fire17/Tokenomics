// CI render proof for VAL-PAGINATION-001 (SPA half): the SPA consumes PAGED
// list responses rather than assuming full lists. Runs the REAL production
// FleetView module under node with the minimal DOM shim (domshim.ts) against a
// call-recording fetch fixture that serves a two-page fleet feed. Compiled +
// executed by cmd/tokenomicsd/spa_pagination_test.go; any failed assertion
// exits non-zero.
//
// Asserted behaviors (the contract's Evidence clause):
//   1. The first render consumes ONE bounded page (?limit=), renders only that
//      page's tiles, and surfaces the server's `next` cursor as a "load more"
//      control — it never assumes the list is complete.
//   2. Activating "load more" REQUESTS THE NEXT PAGE (a second GET carrying
//      the server-issued cursor verbatim) and appends the new page's tiles.
//   3. Exhaustion (empty `next`) retires the control — no further requests.
import { DomElement, findAll, flush } from './domshim.js';
import { h, render } from 'preact';
import { sessionState } from '../src/session.jsx';
import { FleetView } from '../src/views/fleet.js';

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

function dev(id: string, mult: number) {
  return {
    dev_id: id,
    name: id,
    status: 'active',
    consents: { status: 'granted', scopes: ['usage'] },
    multiplier_effective: mult,
  };
}

// Two-page feed: page 1 carries the summary + a live cursor; page 2 exhausts.
const page1 = {
  etag: 'W/"p1"',
  generated_at: '2026-07-09T00:00:00Z',
  summary: {
    aggregate_multiplier: 2.0,
    aggregate_devs: 3,
    online: 3,
    revoked: 0,
    stale: 0,
    on_latest: 3,
    drift: 0,
    apply_errors: 0,
    pending_rollout_pct: 0,
    freeze: false,
  },
  devs: [dev('d1', 2.1), dev('d2', 1.8)],
  next: '2',
};
const page2 = {
  etag: 'W/"p2"',
  generated_at: '2026-07-09T00:00:01Z',
  devs: [dev('d3', 2.4)],
  next: '',
};

type Call = { method: string; url: string };
const calls: Call[] = [];
const fleetCalls = () => calls.filter((c) => c.method === 'GET' && c.url.includes('/fleet') && !c.url.includes('/fleet/events'));

g.fetch = (url: unknown, opts?: { method?: string }) => {
  const u = String(url);
  const method = (opts?.method || 'GET').toUpperCase();
  calls.push({ method, url: u });
  if (method === 'GET' && u.includes('/fleet/events')) return new Promise<never>(() => {}); // SSE: keep pending
  if (method === 'GET' && u.includes('/fleet')) {
    const cursor = new URL('http://spa.test' + u).searchParams.get('cursor');
    return Promise.resolve(json(cursor === '2' ? page2 : page1));
  }
  return Promise.resolve(json({}));
};

sessionState.value = {
  sub: 'alice',
  email: 'alice@corp.test',
  role: 'owner',
  capabilities: ['read_fleet'],
};

function mount(vnode: ReturnType<typeof h>): DomElement {
  const root = new DomElement('body');
  render(vnode, root as unknown as Element);
  return root;
}

const tiles = (root: DomElement) => findAll(root, (el) => 'data-dev-id' in el.attributes);
const loadMoreBtn = (root: DomElement) =>
  findAll(root, (el) => el.attributes['data-action'] === 'load-more')[0];

// ---- 1. first render: one bounded page, cursor surfaced ----------------------

const root = mount(h(FleetView, {}));
await flush(40);
{
  const first = fleetCalls();
  assert(first.length === 1, `initial load issues exactly one fleet GET (got ${first.length})`);
  const q = new URL('http://spa.test' + (first[0]?.url ?? '')).searchParams;
  assert(q.get('limit') !== null, `initial fleet GET is bounded with ?limit= (got ${first[0]?.url})`);
  assert(q.get('cursor') === null, 'initial fleet GET carries no cursor');
  assert(tiles(root).length === 2, `first page renders exactly its 2 tiles, not a full list (got ${tiles(root).length})`);
  assert(!!loadMoreBtn(root), 'a live next cursor surfaces the "load more" control');
}

// ---- 2. load-more requests THE NEXT PAGE and appends it ----------------------

{
  loadMoreBtn(root)?.dispatch('click');
  await flush(40);
  const pages = fleetCalls();
  assert(pages.length === 2, `load-more issues a second fleet GET (got ${pages.length})`);
  const q = new URL('http://spa.test' + (pages[1]?.url ?? '')).searchParams;
  assert(q.get('cursor') === '2', `the second GET advances the server-issued cursor verbatim (got cursor=${q.get('cursor')})`);
  const ids = tiles(root).map((el) => el.attributes['data-dev-id']);
  assert(ids.length === 3, `page 2 appends its tile: 3 total (got ${ids.length})`);
  assert(ids.includes('d1') && ids.includes('d2') && ids.includes('d3'), `both pages' devs render (got ${JSON.stringify(ids)})`);
}

// ---- 3. exhaustion retires the control ---------------------------------------

{
  assert(!loadMoreBtn(root), 'an empty next cursor removes the "load more" control');
  assert(fleetCalls().length === 2, 'no further page requests after exhaustion');
}

if (failures > 0) {
  console.error(`${failures} assertion(s) failed`);
  process.exit(1);
}
console.log('SPA pagination OK: bounded first page + cursor advance + exhaustion (VAL-PAGINATION-001)');
