// CI check for the coalesced/throttled aria-live announcer (VAL-UI-002) on the
// REAL production module web/src/live.ts, using an injected clock + scheduler so
// throttling is deterministic. A failed assertion exits non-zero.
import { makeAnnouncer, type Announcement } from '../src/live.js';

function assert(cond: boolean, msg: string): void {
  if (!cond) {
    console.error('FAIL: ' + msg);
    process.exit(1);
  }
}

const emitted: Announcement[] = [];
let now = 0;
const timers: Array<{ at: number; cb: () => void }> = [];
const ann = makeAnnouncer((a) => emitted.push(a), {
  throttleMs: 1000,
  now: () => now,
  schedule: (cb, ms) => {
    const h = { at: now + ms, cb };
    timers.push(h);
    return h;
  },
  cancel: (h) => {
    const i = timers.indexOf(h as { at: number; cb: () => void });
    if (i >= 0) timers.splice(i, 1);
  },
});

function tick(to: number): void {
  now = to;
  for (const timr of [...timers]) {
    if (timr.at <= now) {
      timers.splice(timers.indexOf(timr), 1);
      timr.cb();
    }
  }
}

// Flood 100 rollout events within one throttle window — must NOT announce 100
// times. The first is immediate; the rest coalesce to the LATEST and flush once
// when the window elapses (VAL-UI-002 — no per-event spam).
for (let i = 1; i <= 100; i++) ann.announce('rollout', 'Rollout ' + i + '%');
assert(emitted.length === 1, 'first rollout announces immediately; the flood does not spam (got ' + emitted.length + ')');
assert(emitted[0].politeness === 'polite', 'rollout is polite');
tick(1000);
assert(emitted.length === 2, 'the coalesced flood flushes exactly once at the window (got ' + emitted.length + ')');
assert(emitted[1].text.includes('100%'), 'the coalesced flush carries the LATEST value, not the first');

// A freeze is assertive AND immediate — it bypasses the throttle entirely.
const before = emitted.length;
ann.announce('freeze', 'Fleet freeze engaged');
assert(emitted.length === before + 1, 'freeze announces immediately (assertive, bypasses throttle)');
assert(emitted[emitted.length - 1].politeness === 'assertive', 'freeze uses the assertive region');

// Rollout + staleness in the same window coalesce into ONE polite summary.
tick(3000);
emitted.length = 0;
ann.announce('rollout', 'Rollout 50%'); // immediate (window elapsed)
ann.announce('staleness', 'Connection retrying');
ann.announce('rollout', 'Rollout 60%');
assert(emitted.length === 1, 'the first announce in a fresh window flushes immediately');
tick(now + 1000);
assert(emitted.length === 2, 'the trailing coalesced summary flushes once');
assert(
  emitted[1].text.includes('60%') && emitted[1].text.includes('retrying'),
  'the summary coalesces the latest rollout + staleness into one message',
);

console.log('live-region OK: coalesced/throttled polite announcements, immediate assertive freeze (VAL-UI-002)');
