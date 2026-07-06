// CI check for VAL-FLEET-031: the usage/cost view's decode target exposes ONLY
// the enumerated usage-scope fields + the server-DERIVED cost (RES-8 / OQ-1) —
// there is NO free-form catch-all bag. An out-of-allowlist key on the wire object
// is IGNORED, never surfaced; cost is the derived figure (adds no allowlist
// entry), and it is absent → "—" rather than a fabricated $0 (VAL-FLEET-029).
//
// Compiled by cmd/tokenomicsd/spa_usage_decode_test.go over the PRODUCTION
// web/src/detail.types.ts. A failed assertion exits non-zero.
import {
  decodeUsageBlock,
  decodeMoney,
  formatMoney,
  USAGE_BLOCK_FIELDS,
  DEV_MODEL_USAGE_FIELDS,
} from '../src/detail.types.js';

function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    process.exit(1);
  }
}

const ALLOW = new Set<string>(USAGE_BLOCK_FIELDS as readonly string[]);
const MODEL_ALLOW = new Set<string>(DEV_MODEL_USAGE_FIELDS as readonly string[]);

// A usage block as the spine ships it (from consented usage tokens + derived
// cost), but with HOSTILE out-of-allowlist keys injected — a catch-all bag, a raw
// prompt, a secret, a NEVER-tier path. The decode target must drop every one.
const hostile = {
  as_of: '2026-07-02T12:00:00Z',
  total_tokens: 500000,
  by_model: [
    {
      model: 'opus',
      input_tokens: 300000,
      output_tokens: 200000,
      total_tokens: 500000,
      cost: { amount: 12.34, currency: 'USD' },
      // out-of-allowlist injections on a model row:
      path: '/Users/alice/.claude',
      raw_prompt: 'do not leak me',
      secret_api_key: 'sk-should-never-surface',
    },
  ],
  cost: { amount: 12.34, currency: 'USD' },
  // out-of-allowlist injections on the block:
  catch_all: { anything: 'goes' },
  'usage.raw_text': 'nope',
  secret: 'sk-nope',
  hostname: 'alice-mbp',
} as unknown;

const block = decodeUsageBlock(hostile);
assert(block !== null, 'a usage block must decode');

// The decode target exposes ONLY the enumerated allowlist keys.
for (const k of Object.keys(block!)) {
  assert(ALLOW.has(k), `usage decode target must expose only enumerated fields — leaked "${k}"`);
}
// Every hostile block key was dropped.
for (const banned of ['catch_all', 'usage.raw_text', 'secret', 'hostname']) {
  assert(!(banned in (block as unknown as Record<string, unknown>)), `out-of-allowlist key "${banned}" must be dropped`);
}

// Per-model rows are likewise a closed set — path/raw_prompt/secret dropped.
const row = block!.by_model[0] as unknown as Record<string, unknown>;
for (const k of Object.keys(row)) {
  assert(MODEL_ALLOW.has(k), `usage model row must expose only enumerated fields — leaked "${k}"`);
}
for (const banned of ['path', 'raw_prompt', 'secret_api_key']) {
  assert(!(banned in row), `model-row out-of-allowlist key "${banned}" must be dropped`);
}

// Cost is the DERIVED figure — decoded as { amount, currency }, never computed.
assert(block!.cost !== undefined && block!.cost.amount === 12.34, 'derived cost decodes verbatim');
assert(block!.cost!.currency === 'USD', 'cost currency decodes verbatim');
assert(block!.total_tokens === 500000, 'total_tokens decodes verbatim');

// Absent cost → undefined → the view shows "—", NEVER a fabricated $0
// (VAL-FLEET-029, honest-empty).
const noCost = decodeUsageBlock({ as_of: '', total_tokens: 10, by_model: [] });
assert(noCost!.cost === undefined, 'a usage block with no cost decodes cost as undefined');
assert(formatMoney(noCost!.cost) === '—', 'absent cost renders "—", not $0');
assert(decodeMoney(undefined) === undefined, 'decodeMoney(undefined) is undefined (no fabrication)');
assert(decodeMoney({ amount: 0 }) !== undefined && decodeMoney({ amount: 0 })!.amount === 0, 'a real $0 is still a value (distinct from absent)');

console.log('usage-decode OK: closed enumerated allowlist, out-of-allowlist keys dropped, derived cost absent→"—" (VAL-FLEET-031/029)');
