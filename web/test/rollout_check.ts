// CI check for the rollout view-model (VAL-ROLLOUT-002/003/004/005) on the REAL
// production module web/src/rolloutmodel.ts — compiled by the Go harness
// (cmd/tokenomicsd/spa_rollout_ux_test.go) and run under node. A failed
// assertion exits non-zero.
import {
  parseProgression,
  rolloutFromEvent,
  clampPct,
  histogramRows,
  maxCount,
} from '../src/rolloutmodel.js';

function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    process.exit(1);
  }
}

// VAL-ROLLOUT-002: read whichever progression field the spine ships — waves OR
// rings — never a hardcoded label. Both fixtures must render via the SAME code.
const wavesFix = { waves: [{ label: 'wave 1', pct: 10 }, { label: 'wave 2', pct: 50 }] };
const ringsFix = { rings: [{ name: 'canary ring' }, { name: 'broad ring' }] };
const pw = parseProgression(wavesFix)!;
const pr = parseProgression(ringsFix)!;
assert(pw.kind === 'waves', 'waves fixture → kind "waves" (read the field, VAL-ROLLOUT-002)');
assert(pr.kind === 'rings', 'rings fixture → kind "rings" (read the field, VAL-ROLLOUT-002)');
assert(pw.stages.length === 2 && pw.stages[0].label === 'wave 1', 'waves stages parsed');
assert(pr.stages.length === 2 && pr.stages[0].label === 'canary ring', 'rings stages parsed (name→label)');
assert(parseProgression({ kind: 'phases', stages: ['a', 'b'] })!.kind === 'phases', 'explicit {kind,stages} passthrough — future vocab works');
assert(parseProgression({ nope: 1 }) === null, 'no progression field → null (no fabrication)');

// VAL-ROLLOUT-003: RolloutRail fills live from rollout{assignment_id,pct}.
let st = rolloutFromEvent({ assignment_id: 'as-1', pct: 10 })!;
assert(st.pct === 10 && !st.halted, 'first event fills to 10%');
st = rolloutFromEvent({ assignment_id: 'as-1', pct: 55 }, st)!;
assert(st.pct === 55, 'successive event advances the fill to 55% (no refetch)');
st = rolloutFromEvent({ assignment_id: 'as-1', pct: 100 }, st)!;
assert(st.pct === 100, 'fill reaches 100%');
assert(clampPct(150) === 100 && clampPct(-5) === 0 && clampPct(NaN) === 0, 'pct is clamped 0..100');
assert(rolloutFromEvent({ pct: 10 }) === null, 'no assignment_id → ignored');

// VAL-ROLLOUT-004: halted:true → red rail (halted flag) + reason; a halt event
// omitting pct preserves the last fill.
const halted = rolloutFromEvent({ assignment_id: 'as-1', halted: true, reason: 'failure-% exceeded 5%' }, st)!;
assert(halted.halted === true, 'halted:true sets the halted flag (red rail)');
assert(halted.reason === 'failure-% exceeded 5%', 'halt reason carried through');
assert(halted.pct === 100, 'halt event without pct preserves the last fill');

// VAL-ROLLOUT-001/005: histogram rows come from the PRE-AGGREGATED buckets and
// sort by count desc; drift/pending are derived from the summary, not per-dev.
const rows = histogramRows([
  { agent_ver: '1.2.0', cli_ver: '1.2.0', count: 3 },
  { agent_ver: '1.1.0', cli_ver: '1.1.0', count: 8 },
  { agent_ver: '1.0.0', cli_ver: '0.9.0', count: 1 },
]);
assert(rows[0].count === 8 && rows[0].version === '1.1.0', 'busiest bucket first; version pair labeled');
assert(rows[2].version === '1.0.0 / 0.9.0', 'mismatched agent/cli renders "agent / cli"');
assert(maxCount(rows) === 8, 'maxCount is the tallest bar (SVG scale denominator)');

console.log('rollout-model OK: progression read-not-assumed, rail fill + halt, pre-aggregated histogram (VAL-ROLLOUT-001..005)');
