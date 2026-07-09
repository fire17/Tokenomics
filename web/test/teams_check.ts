// CI render proof for VAL-SPA-TEAMS-UI-001, run on the REAL production view
// modules under node with the minimal DOM shim (domshim.ts). Compiled + executed
// by cmd/tokenomicsd/spa_teams_test.go; any failed assertion exits non-zero.
//
// Asserted behaviors (the contract's Evidence clause):
//   1. The Teams management view loads: it lists the org's teams (derived from
//      admin scopes + device team_ids) and the admin roster with the
//      'team-admin' role literal rendered as live UI (role pill + the
//      fails-closed empty-scope warning).
//   2. A team assignment is performed through the teams API: the inline editor
//      PUTs /v1/admins/{sub}/teams exactly once with the entered list, and the
//      roster re-reads the server state (no optimistic merge).
//   3. The fleet team filter narrows the device list: selecting a team renders
//      only that team's tiles (team_id, api.dtos.ts); clearing it restores all.
import { DomElement, byAttr, findAll, flush, textContent } from './domshim.js';
import { h, render } from 'preact';
import { sessionState } from '../src/session.jsx';
import { teamFilter } from '../src/store.jsx';
import { FleetView } from '../src/views/fleet.js';
import { TeamsView } from '../src/views/teams.js';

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

function clickByAction(root: DomElement, action: string, i = 0): void {
  const els = findAll(root, (el) => el.attributes['data-action'] === action);
  els[i]?.dispatch('click');
}

// ---- fetch fixture: records calls; PUT mutates server-side state so the
// post-save re-read proves the roster reflects the SERVER, not a local merge.
type Call = { method: string; url: string; body: string };
const calls: Call[] = [];
function count(method: string, urlPart: string): number {
  return calls.filter((c) => c.method === method && c.url.includes(urlPart)).length;
}
function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { 'Content-Type': 'application/json' },
  });
}

let bobTeams: string[] = []; // team-admin with EMPTY scope until assigned

const fleetPage = {
  etag: 'W/"t1"',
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
  devs: [
    { dev_id: 'd1', name: 'alpha', status: 'active', team_id: 'team-a', consents: { status: 'granted', scopes: ['usage'] }, multiplier_effective: 2.1 },
    { dev_id: 'd2', name: 'bravo', status: 'active', team_id: 'team-b', consents: { status: 'granted', scopes: ['usage'] }, multiplier_effective: 1.8 },
    { dev_id: 'd3', name: 'charlie', status: 'active', consents: { status: 'granted', scopes: ['usage'] }, multiplier_effective: 2.4 },
  ],
  next: null,
};

g.fetch = (url: unknown, opts?: { method?: string; body?: unknown }) => {
  const u = String(url);
  const method = (opts?.method || 'GET').toUpperCase();
  calls.push({ method, url: u, body: String(opts?.body ?? '') });
  if (method === 'GET' && u.includes('/fleet/events')) return new Promise<never>(() => {}); // SSE: keep pending
  if (method === 'GET' && u.includes('/fleet')) return Promise.resolve(json(fleetPage));
  if (method === 'GET' && u.includes('/admins'))
    return Promise.resolve(
      json({
        admins: [
          { sub: 'alice', email: 'alice@corp.test', role: 'owner', teams: ['*'], created_at: '2026-07-01T00:00:00Z' },
          { sub: 'bob', email: 'bob@corp.test', role: 'team-admin', teams: bobTeams, created_at: '2026-07-02T00:00:00Z' },
        ],
        next_cursor: null,
      }),
    );
  if (method === 'PUT' && u.includes('/admins/bob/teams')) {
    bobTeams = (JSON.parse(String(opts?.body)) as { teams: string[] }).teams;
    return Promise.resolve(json({ sub: 'bob', teams: bobTeams }));
  }
  return Promise.resolve(json({}));
};

sessionState.value = {
  sub: 'alice',
  email: 'alice@corp.test',
  role: 'owner',
  capabilities: ['read_fleet', 'manage_admins'],
};

// ---- 3. fleet team filter narrows the device list ---------------------------

const fleetRoot = mount(h(FleetView, {}));
await flush(40);
{
  const tiles = findAll(fleetRoot, (el) => 'data-dev-id' in el.attributes);
  assert(tiles.length === 3, `fleet renders all 3 device tiles before filtering (got ${tiles.length})`);
  const sel = byAttr(fleetRoot, 'data-team-filter');
  assert(!!sel, 'fleet renders the team filter select once team_ids are present');
  const opts = findAll(fleetRoot, (el) => el.localName === 'option').map((o) => o.attributes['value']);
  assert(
    opts.includes('') && opts.includes('team-a') && opts.includes('team-b'),
    `filter offers All + each device team (got ${JSON.stringify(opts)})`,
  );

  sel?.dispatch('change', { currentTarget: { value: 'team-a' } });
  await flush();
  const narrowed = findAll(fleetRoot, (el) => 'data-dev-id' in el.attributes);
  assert(narrowed.length === 1, `selecting team-a narrows the list to 1 tile (got ${narrowed.length})`);
  assert(narrowed[0]?.attributes['data-dev-id'] === 'd1', 'the remaining tile is team-a\'s device (d1)');

  sel?.dispatch('change', { currentTarget: { value: '' } });
  await flush();
  assert(
    findAll(fleetRoot, (el) => 'data-dev-id' in el.attributes).length === 3,
    'clearing the filter restores all 3 tiles',
  );
}

// ---- 1. Teams management view loads: teams + admins, live role literal -------

const teamsRoot = mount(h(TeamsView, {}));
await flush(40);
{
  assert(!!byAttr(teamsRoot, 'data-teams-roster'), 'teams view renders the teams roster');
  const teamRows = findAll(teamsRoot, (el) => 'data-team' in el.attributes).map((el) => el.attributes['data-team']);
  assert(
    teamRows.includes('team-a') && teamRows.includes('team-b'),
    `teams roster derives team-a + team-b from device team_ids (got ${JSON.stringify(teamRows)})`,
  );
  const bob = findAll(teamsRoot, (el) => el.attributes['data-admin'] === 'bob')[0];
  assert(!!bob, 'admin roster lists bob');
  assert(bob?.attributes['data-admin-role'] === 'team-admin', "bob's row renders the 'team-admin' role literal as live UI");
  assert(!!byAttr(teamsRoot, 'data-admin-noscope'), 'a team-scoped role with no teams shows the fails-closed warning');
}

// ---- 2. assignment goes through the teams API --------------------------------

{
  assert(count('PUT', '/admins/bob/teams') === 0, 'no team assignment PUT before the user saves');
  const bob = findAll(teamsRoot, (el) => el.attributes['data-admin'] === 'bob')[0]!;
  clickByAction(bob, 'edit-teams');
  await flush();
  const input = byAttr(teamsRoot, 'data-teams-input');
  assert(!!input, 'Assign teams opens the inline scope editor');
  input?.dispatch('input', { currentTarget: { value: 'team-a' } });
  await flush(); // let the controlled-input state land so Save's closure sees it
  clickByAction(teamsRoot, 'save-teams');
  await flush(40);
  assert(count('PUT', '/admins/bob/teams') === 1, 'Save PUTs /v1/admins/bob/teams exactly once');
  const put = calls.find((c) => c.method === 'PUT' && c.url.includes('/admins/bob/teams'));
  assert(put?.body === '{"teams":["team-a"]}', `PUT body carries the entered list (got ${put?.body})`);
  const bobAfter = findAll(teamsRoot, (el) => el.attributes['data-admin'] === 'bob')[0];
  const bobScope = bobAfter ? byAttr(bobAfter, 'data-admin-teams') : null;
  assert(
    bobScope?.attributes['data-admin-teams'] === 'team-a',
    'the roster re-reads the SERVER state: bob now scoped to team-a',
  );
  assert(!byAttr(teamsRoot, 'data-admin-noscope'), 'the fails-closed warning clears once a scope is assigned');
}

// ---- teams roster → fleet: the one-click filter handoff ----------------------

{
  teamFilter.value = '';
  const link = findAll(teamsRoot, (el) => el.attributes['data-team-link'] === 'team-a')[0];
  assert(!!link, 'each team offers a "view in fleet" action');
  link?.dispatch('click');
  await flush();
  assert(teamFilter.value === 'team-a', '"view in fleet" applies the fleet team filter');
  const narrowed = findAll(fleetRoot, (el) => 'data-dev-id' in el.attributes);
  assert(narrowed.length === 1 && narrowed[0]?.attributes['data-dev-id'] === 'd1',
    'the fleet board narrows to the team picked in the teams view');
}

if (failures > 0) {
  console.error(`${failures} assertion(s) failed`);
  process.exit(1);
}
console.log('teams UI OK: teams view + API assignment + fleet team filter (VAL-SPA-TEAMS-UI-001)');
