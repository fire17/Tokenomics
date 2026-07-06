// CI check for VAL-SPA-029: the SPA's messaging decode target types `seq` as a
// SIGNED 64-bit integer (bigint) — 0 is the unsent-local sentinel and values
// beyond float53 precision survive exactly. Compiled by the Go test harness
// (cmd/tokenomicsd/spa_seq_int64_test.go) and executed under node; a failed
// assertion exits non-zero.
import { decodeMessage, isUnsent, SeqUnsent } from '../src/wire.js';

function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    process.exit(1);
  }
}

// 1) seq: 0 → the unsent-local sentinel, decoded as bigint 0n.
const unsent = decodeMessage(
  '{"schema_version":"1","id":"m1","thread_id":"t1","from":"dev-a","kind":"chat","seq":0,"at":"2026-07-03T00:00:00Z"}',
);
assert(typeof unsent.seq === 'bigint', 'seq must decode as bigint, got ' + typeof unsent.seq);
assert(unsent.seq === 0n && unsent.seq === SeqUnsent, 'seq 0 must equal the unsent sentinel');
assert(isUnsent(unsent), 'seq 0 must report isUnsent');

// 2) 2^53+1 is NOT representable as a float64 (rounds to ...992): the decode
// must preserve the exact digits — the trap this contract exists for.
const big = decodeMessage('{"id":"m2","thread_id":"t1","from":"srv","kind":"chat","seq":9007199254740993,"at":""}');
assert(big.seq === 9007199254740993n, '2^53+1 must survive exactly, got ' + big.seq);
assert(!isUnsent(big), 'assigned seq must not be unsent');

// 3) int64 max.
const max = decodeMessage('{"id":"m3","thread_id":"t1","from":"srv","kind":"chat","seq":9223372036854775807,"at":""}');
assert(max.seq === 9223372036854775807n, 'int64 max must survive exactly, got ' + max.seq);

// 4) SIGNED: a negative value decodes (int64, not uint64).
const neg = decodeMessage('{"id":"m4","thread_id":"t1","from":"srv","kind":"chat","seq":-7,"at":""}');
assert(neg.seq === -7n, 'signed seq must decode, got ' + neg.seq);

// 5) A non-integer seq is rejected, never silently truncated.
let rejected = false;
try {
  decodeMessage('{"id":"m5","thread_id":"t1","from":"srv","kind":"chat","seq":1.5,"at":""}');
} catch {
  rejected = true;
}
assert(rejected, 'non-integer seq must be rejected');

console.log('seq-int64 OK: sentinel 0n, 2^53+1 exact, int64 max exact, signed, non-integer rejected');
