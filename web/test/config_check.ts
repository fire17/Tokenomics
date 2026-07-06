// CI proof for the config-editor SPA logic (VAL-CONFIG-006..018), run on the REAL
// production modules (web/src/config/model.ts + preview.ts). Compiled by the Go
// harness cmd/tokenomicsd/spa_config_test.go and executed under node; any failed
// assertion exits non-zero. This is the browser-independent logic floor; the
// live browser pass proves the same behaviors on the rendered surface.

import {
  LRUConfigCache,
  affectedCount,
  aggregateArc,
  decodeSensitivity,
  deltaPillText,
  formulaText,
  lintPolicy,
  parseRawPolicy,
  renderableDiff,
  schemaFormFields,
  serializePolicy,
  spendCaveat,
  spendFigure,
  type JSONSchema,
  type PreviewResponse,
} from '../src/config/model.js';
import { PreviewController } from '../src/config/preview.js';

let failures = 0;
function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    failures++;
  }
}
const sleep = (ms: number) => new Promise((r) => setTimeout(r, ms));

// A representative openapi `Policy` schema (mirrors jsonSchemaOf(policy.Policy)).
const policySchema: JSONSchema = {
  type: 'object',
  required: ['version', 'tools'],
  properties: {
    version: { type: 'integer' },
    organization: { type: 'string' },
    rev: { type: 'string' },
    tools: {
      type: 'array',
      items: {
        type: 'object',
        properties: { id: { type: 'string' }, state: { type: 'string' } },
      },
    },
    locks: { type: 'array', items: { type: 'string' } },
    sensitivity: { type: 'object', properties: { default_sensitive: { type: 'boolean' } } },
  },
};

const previewFixture: PreviewResponse = {
  schema_version: '1',
  diff: {
    groups: [
      {
        kind: 'rec',
        title: 'Recommendations',
        entries: [
          { op: 'added', id: 'auto-compaction', label: 'auto-compaction', to: 'required' },
          { op: 'changed', id: 'nexus', label: 'nexus', from: 'optional', to: 'required' },
        ],
      },
    ],
  },
  fleet_delta: {
    schema_version: '1',
    per_dev: [
      { dev_id: 'd1', current: 2, desired: 3, ratio: 1.5, weight: 0.4 },
      { dev_id: 'd2', current: 1.25, desired: 2.5, ratio: 2, weight: 0.6 },
    ],
    aggregate: 1.77,
    formula: 'Aggregate is the token-weighted geometric mean of each device ratio.',
  },
  affected: 2,
  has_spend: true,
};

// ---- VAL-CONFIG-006: SchemaForm generated from the schema --------------------
{
  const fields = schemaFormFields(policySchema);
  const byName = new Map(fields.map((f) => [f.name, f]));
  assert(byName.has('version') && byName.get('version')!.control === 'number', 'version → number control');
  assert(byName.has('organization') && byName.get('organization')!.control === 'text', 'organization → text');
  assert(byName.has('tools') && byName.get('tools')!.control === 'array', 'tools → array control');
  assert(byName.get('version')!.required === true, 'version marked required');

  // Add a NEW field to the schema → a new control appears with ZERO UI change.
  const extended: JSONSchema = {
    ...policySchema,
    properties: { ...policySchema.properties, budget_usd: { type: 'number' } },
  };
  const extFields = schemaFormFields(extended);
  const budget = extFields.find((f) => f.name === 'budget_usd');
  assert(!!budget && budget.control === 'number', 'newly-added schema field renders as a control (VAL-CONFIG-006)');
  assert(extFields.length === fields.length + 1, 'exactly one new control added');
}

// ---- VAL-CONFIG-007: raw tab round-trips unknown fields byte-for-byte --------
{
  const withUnknown = {
    version: 2,
    tools: [{ id: 'plan-arbitrage', state: 'required' }],
    future_field: { nested: ['a', 'b'], n: 42 },
    x_experimental: 'keep-me-verbatim',
  };
  const raw = serializePolicy(withUnknown);
  const back = parseRawPolicy(raw);
  assert(JSON.stringify(back.future_field) === JSON.stringify(withUnknown.future_field), 'unknown object field preserved');
  assert(back.x_experimental === 'keep-me-verbatim', 'unknown scalar field preserved byte-for-byte (VAL-CONFIG-007)');
  // A second round-trip is stable.
  assert(serializePolicy(back) === raw, 'round-trip is stable');
}

// ---- VAL-CONFIG-010: structured grouped diff with non-color op cues ----------
{
  const rd = renderableDiff(previewFixture.diff);
  assert(rd.groups.length === 1 && rd.groups[0].kind === 'rec', 'diff grouped by rec');
  const e = rd.groups[0].entries[0];
  assert(!!e.icon && e.icon !== '' && e.opLabel === 'Added', 'op has a non-color icon + label (VAL-CONFIG-010)');
  assert(typeof e.hue === 'string' && e.hue.length > 0, 'op has a hue');
  // Non-color cue: the icon distinguishes add vs remove independent of color.
  const removed = renderableDiff({
    groups: [{ kind: 'rec', title: 'R', entries: [{ op: 'removed', id: 'x', label: 'x' }] }],
  });
  assert(removed.groups[0].entries[0].icon !== e.icon, 'added and removed have DISTINCT icons (not color alone)');
}

// ---- VAL-CONFIG-011: unknown kind / op logged and ignored, rest renders ------
{
  const messy = {
    groups: [
      { kind: 'rec', title: 'R', entries: [{ op: 'added', id: 'ok', label: 'ok' }, { op: 'exploded', id: 'bad', label: 'bad' }] },
      { kind: 'from-the-future', title: 'F', entries: [{ op: 'added', id: 'z', label: 'z' }] },
    ],
  };
  const rd = renderableDiff(messy);
  assert(rd.groups.length === 1, 'unknown group kind skipped, known group kept (VAL-CONFIG-011)');
  assert(rd.skippedGroups === 1 && rd.skippedEntries === 1, 'skip counters accurate');
  assert(rd.groups[0].entries.length === 1 && rd.groups[0].entries[0].id === 'ok', 'unknown op skipped, known entry kept');
}

// ---- VAL-CONFIG-012: DeltaPill uses the payload RATIO verbatim ---------------
{
  // Craft a payload whose ratio is DELIBERATELY not desired/current, to prove we
  // render the server's ratio, never a client division.
  const d = { dev_id: 'x', current: 2, desired: 3, ratio: 9.99, weight: 1 };
  const text = deltaPillText(d);
  assert(text.includes('9.99'), 'DeltaPill renders the payload ratio verbatim, not desired/current (VAL-CONFIG-012)');
  assert(text === '×2.00 → ×3.00 (×9.99)', 'DeltaPill format is ×current → ×desired (×ratio)');
}

// ---- VAL-CONFIG-013: formula rendered byte-identical -------------------------
{
  assert(formulaText(previewFixture.fleet_delta) === previewFixture.fleet_delta.formula, 'formula byte-identical (VAL-CONFIG-013)');
}

// ---- VAL-CONFIG-014: affected count from the payload -------------------------
{
  assert(affectedCount(previewFixture) === 2, 'affected count from payload (VAL-CONFIG-014)');
}

// ---- VAL-CONFIG-015: no spend → "—" + caveat, never a zero -------------------
{
  const noSpend: PreviewResponse = {
    ...previewFixture,
    has_spend: false,
    caveat: 'No consented spend data yet — projection only.',
  };
  assert(spendFigure(noSpend, '$1,234') === '—', 'no-spend figure renders — (VAL-CONFIG-015)');
  assert(spendCaveat(noSpend).length > 0, 'no-spend caveat present');
  assert(spendFigure(previewFixture, '$1,234') === '$1,234', 'with-spend figure renders the real value');
  assert(spendCaveat(previewFixture) === '', 'with-spend has no caveat');
}

// ---- VAL-CONFIG-016: aggregate arc reflects fleet_delta.aggregate ------------
{
  const arc = aggregateArc(previewFixture);
  assert(arc.to === previewFixture.fleet_delta.aggregate, 'arc.to == fleet_delta.aggregate (VAL-CONFIG-016)');
  assert(arc.from === 1 && arc.show === true, 'arc animates from the neutral baseline and shows on spend');
  assert(aggregateArc({ ...previewFixture, has_spend: false }).show === false, 'arc hidden on no spend');
}

// ---- VAL-CONFIG-017: PolicyDoc sensitivity binds the RES-4 keys --------------
{
  const s = decodeSensitivity({
    default_sensitive: true,
    non_sensitive_repos: ['github.com/acme/*'],
    required_auth_for_sensitive: ['oauth'],
    non_sensitive_remotes: ['SHOULD-BE-IGNORED'], // the WRONG legacy key
  });
  assert(s.default_sensitive === true, 'binds default_sensitive');
  assert(s.non_sensitive_repos.length === 1 && s.non_sensitive_repos[0] === 'github.com/acme/*', 'binds non_sensitive_repos');
  assert(s.required_auth_for_sensitive.length === 1, 'binds required_auth_for_sensitive (VAL-CONFIG-017)');
  assert(!('non_sensitive_remotes' in (s as object)), 'non_sensitive_remotes is NOT the accepted shape');
  // A non_sensitive_remotes-only fixture yields an empty repos list (not accepted).
  const wrong = decodeSensitivity({ non_sensitive_remotes: ['x'] });
  assert(wrong.non_sensitive_repos.length === 0, 'non_sensitive_remotes fixture is rejected');
}

// ---- VAL-CONFIG-018: LRU config-rev cache bounded at 128 ---------------------
{
  const cache = new LRUConfigCache(128);
  for (let i = 0; i < 200; i++) {
    cache.put('rev-' + i, { id: 'rev-' + i, config_id: 'c', rev: 'rev-' + i, name: 'n', policy: {}, is_org_default: false, created_at: '' });
  }
  assert(cache.size === 128, 'cache bounded at 128 (VAL-CONFIG-018)');
  assert(!cache.has('rev-0') && !cache.has('rev-71'), 'least-recently-used revs evicted');
  assert(cache.has('rev-199') && cache.has('rev-72'), 'most-recent 128 retained');
  // Touch an old-ish entry so it survives further insertion (LRU recency).
  cache.get('rev-72');
  cache.put('rev-200', { id: 'rev-200', config_id: 'c', rev: 'rev-200', name: 'n', policy: {}, is_org_default: false, created_at: '' });
  assert(cache.has('rev-72'), 'touched entry survives (LRU recency honored)');
  assert(cache.size === 128, 'cache still 128 after touch+insert');
}

// ---- VAL-CONFIG-008: client lint gates the preview call ----------------------
async function testLintGate(): Promise<void> {
  let fetched = 0;
  let lintErrs: unknown[] = [];
  const ctrl = new PreviewController({
    schema: () => policySchema,
    fetchPreview: async () => {
      fetched++;
      return previewFixture;
    },
    onResult: () => {},
    onLintError: (errs) => {
      lintErrs = errs;
    },
    debounceMs: 5,
  });
  // Invalid: version is a string, tools missing.
  await ctrl.run({ version: 'not-an-int' } as unknown as Record<string, unknown>);
  assert(fetched === 0, 'invalid policy BLOCKS the preview fetch (VAL-CONFIG-008)');
  assert(lintErrs.length > 0, 'lint error surfaced instead of preview');
  assert(ctrl.lintBlocked === 1, 'lintBlocked counter incremented');

  // Valid: fetch fires.
  await ctrl.run({ version: 2, tools: [] });
  assert(fetched === 1, 'valid policy proceeds to preview');
}

// ---- VAL-CONFIG-009: debounce 250ms + single-flight with cancel --------------
async function testDebounceSingleFlight(): Promise<void> {
  let fetched = 0;
  const ctrl = new PreviewController({
    schema: () => undefined, // no schema ⇒ lint passes, isolate the debounce
    fetchPreview: async () => {
      fetched++;
      return previewFixture;
    },
    onResult: () => {},
    onLintError: () => {},
    debounceMs: 20,
  });
  // Rapid edits collapse to ONE fetch (debounce).
  for (let i = 0; i < 6; i++) ctrl.schedule({ version: 2, tools: [], n: i } as Record<string, unknown>);
  await sleep(60);
  assert(fetched === 1, 'rapid edits debounce to a single preview (VAL-CONFIG-009)');

  // Single-flight: a new run aborts the in-flight one.
  const results: string[] = [];
  const sf = new PreviewController({
    schema: () => undefined,
    fetchPreview: (policy, signal) =>
      new Promise((resolve, reject) => {
        const id = (policy as { tag?: string }).tag || '?';
        if (signal.aborted) return reject(abortErr());
        signal.addEventListener('abort', () => reject(abortErr()));
        setTimeout(() => resolve({ ...previewFixture, _tag: id } as PreviewResponse), id === 'A' ? 40 : 5);
      }),
    onResult: (pv) => results.push((pv as unknown as { _tag: string })._tag),
    onLintError: () => {},
    debounceMs: 1,
  });
  const runA = sf.run({ tag: 'A' } as Record<string, unknown>); // starts, in-flight
  const runB = sf.run({ tag: 'B' } as Record<string, unknown>); // aborts A, in-flight
  await Promise.all([runA, runB]);
  await sleep(60); // let A's late timer fire (must be ignored)
  assert(sf.aborted === 1, 'the in-flight preview was aborted on a new edit (single-flight, VAL-CONFIG-009)');
  assert(results.length === 1 && results[0] === 'B', 'only the latest preview result is delivered (prior aborted)');
  assert(sf.inFlight() === false, 'no request left in-flight after settle');
}

function abortErr(): Error {
  const e = new Error('aborted');
  e.name = 'AbortError';
  return e;
}

(async () => {
  await testLintGate();
  await testDebounceSingleFlight();
  if (failures > 0) {
    console.error(`config_check: ${failures} FAILURE(S)`);
    process.exit(1);
  }
  console.log('config-editor OK: VAL-CONFIG-006..018 logic proven (schemaform, raw round-trip, lint gate, debounce+single-flight, grouped diff, unknown-kind ignore, verbatim deltapill/formula, affected, no-spend caveat, aggregate arc, sensitivity keys, LRU-128)');
})();
