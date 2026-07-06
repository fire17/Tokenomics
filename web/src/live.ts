// Coalesced + throttled aria-live announcer (VAL-UI-002). Realtime updates must
// NOT announce one message per event (screen-reader spam); instead they
// coalesce to the latest per channel and flush at most once per throttle
// window. `rollout`/`staleness` are polite; `freeze` is assertive and bypasses
// the throttle (an emergency must be spoken immediately).
//
// The scheduling logic is pure/injectable (now + scheduler) so it is
// node-verifiable (web/test/live_check.ts) without a DOM or real timers.

export type LiveChannel = 'rollout' | 'staleness' | 'freeze';
export type Politeness = 'polite' | 'assertive';

export interface Announcement {
  politeness: Politeness;
  text: string;
}

const POLITENESS: Record<LiveChannel, Politeness> = {
  rollout: 'polite',
  staleness: 'polite',
  freeze: 'assertive',
};

export interface AnnouncerOptions {
  throttleMs?: number;
  now?: () => number;
  // schedule(cb, ms) → returns a cancel handle; defaults to setTimeout.
  schedule?: (cb: () => void, ms: number) => unknown;
  cancel?: (handle: unknown) => void;
}

/** makeAnnouncer builds a coalescing/throttling announcer. `emit` is called
 * with the coalesced batch — polite messages are summarized (latest per
 * channel) and rate-limited to one flush per `throttleMs`; an assertive
 * `freeze` flushes immediately, bypassing the throttle. */
export function makeAnnouncer(
  emit: (a: Announcement) => void,
  opts: AnnouncerOptions = {},
) {
  const throttleMs = opts.throttleMs ?? 1000;
  const now = opts.now ?? (() => Date.now());
  const schedule = opts.schedule ?? ((cb, ms) => setTimeout(cb, ms));
  const cancel = opts.cancel ?? ((h) => clearTimeout(h as ReturnType<typeof setTimeout>));

  // Latest polite message per channel (keep-latest coalescing).
  const pending = new Map<LiveChannel, string>();
  let lastFlush = -Infinity;
  let timer: unknown = null;

  function flushPolite(): void {
    timer = null;
    if (pending.size === 0) return;
    lastFlush = now();
    // Coalesce all pending polite channels into ONE summary announcement.
    const parts = Array.from(pending.values());
    pending.clear();
    emit({ politeness: 'polite', text: parts.join(' · ') });
  }

  return {
    /** announce queues a channel update. Freeze is assertive + immediate; the
     * rest coalesce per channel and flush at most once per throttle window. */
    announce(channel: LiveChannel, text: string): void {
      if (POLITENESS[channel] === 'assertive') {
        emit({ politeness: 'assertive', text });
        return;
      }
      pending.set(channel, text);
      const since = now() - lastFlush;
      if (since >= throttleMs) {
        flushPolite();
      } else if (timer === null) {
        timer = schedule(flushPolite, throttleMs - since);
      }
    },
    /** pendingCount is exported for the throttling evidence. */
    pendingCount(): number {
      return pending.size;
    },
    dispose(): void {
      if (timer !== null) {
        cancel(timer);
        timer = null;
      }
    },
  };
}
