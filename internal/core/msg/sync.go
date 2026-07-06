package msg

// sync.go is the offline-outbox sync driver (DESIGN §6/§11/§13/§14,
// VAL-QUEUE-001..008): the Transport seam the spine impl is injected through,
// the documented Backoff and poll-fallback schedules, and the Syncer that
// drives one coalesced Push + one since=N Pull per tick, nudge-triggered
// pulls, and the resident Run loop.
//
// core/msg depends ONLY on the Transport interface (mirrors-not-imports,
// ADR-20): the real HTTPS/mTLS impl over the spine routes lives at the DI
// layer (cmd/tokenomics), which may import wire; this package never does.
//
// Named-not-built seams (P26/RES-21, VAL-QUEUE-009 — documented here, with NO
// machinery in this package):
//   - segmentStore: the per-thread segmented-log store candidate (ADR-M1),
//     profiling-gated; the only consumer of safeio.AppendConfigFile.
//   - SEAM-NOTIFY: external notification fan-out (email/Slack/desktop/push);
//     v1 is the in-CLI badge + SSE/pull only.
//   - SEAM-TRANSPORT: WebSocket transport if SSE proves insufficient; v1 is
//     SSE nudge + HTTPS pull/push behind the Transport interface.

import (
	"context"
	"errors"
	"math"
	"math/rand"
	"sync"
	"time"
)

// Ack is one server acknowledgment of a pushed outbox record: the
// server-assigned per-thread seq for the message identified by its client
// UUID (the idempotency key, RES-11c).
type Ack struct {
	ThreadID   string
	ClientUUID string
	Seq        int64
}

// Transport is the NEEDS-on-spine seam (DESIGN §5.2): core depends only on
// this interface; the injected impl owns HTTP, mTLS, pinning, and the wire
// envelope mirror. The zero transport for tests/offline is any impl that
// fails; absent a Syncer the store is fully functional offline (queue-only).
type Transport interface {
	// Push delivers the outbox flush as ONE coalesced call per sync tick
	// (P7, VAL-QUEUE-005) — the impl may issue one POST /v1/outbox per
	// envelope underneath, but the interface-level batch is the coalescing
	// point. It returns acks for the records the server accepted; on error
	// the returned acks (possibly partial) are still valid — unacked records
	// stay queued for the next tick (at-least-once, VAL-QUEUE-006).
	Push(ctx context.Context, batch []Message) ([]Ack, error)

	// Pull fetches messages with seq > since from GET /v1/inbox?since=N and
	// the server's next cursor. A 304/ETag no-change response surfaces as
	// (nil, since, nil): zero messages re-fetched (VAL-QUEUE-005).
	Pull(ctx context.Context, since int64) (msgs []Message, next int64, err error)

	// Nudge subscribes the SSE GET /v1/nudge stream and calls sink.OnInbox
	// for every "inbox" event, blocking until the stream drops or ctx is
	// cancelled. The impl tracks Last-Event-ID across its own resubscribes;
	// lastEventID seeds the first subscribe ("" = from now). The caller
	// (Syncer.Run) reconnects on the Backoff schedule.
	Nudge(ctx context.Context, lastEventID string, sink NudgeSink) error
}

// NudgeSink receives SSE inbox nudges (DESIGN §5.1 #4): spine's "inbox" event
// fans in here; the Syncer implements it by issuing an authoritative
// Pull(cursor) (VAL-QUEUE-007).
type NudgeSink interface {
	OnInbox(sinceHint int64)
}

// sinkFunc adapts a func to NudgeSink.
type sinkFunc func(sinceHint int64)

func (f sinkFunc) OnInbox(h int64) { f(h) }

// Backoff schedule defaults (DESIGN §13, VAL-QUEUE-006): exponential base 1s
// ×2 per attempt, capped at 60s, with symmetric ±20% jitter. Tuned for
// interactive chat latency (see the messaging DECISIONS ledger — deliberately
// NOT the drafts' 30s→1h telemetry schedule).
const (
	backoffBase   = 1 * time.Second
	backoffFactor = 2.0
	backoffCap    = 60 * time.Second
	backoffJitter = 0.2
)

// Poll fallback defaults (DESIGN §13, P23, VAL-QUEUE-007): the non-resident /
// SSE-less pull interval piggybacks the existing watch/dev tick; standalone
// (the resident Run loop between nudges) it is a generous 60s ±20% jitter
// with a 30s floor. SSE nudge is the event-driven primary; this poll is the
// documented fallback only — the pull path is authoritative, so a missed
// nudge loses no state (RES-16).
const (
	pollFallbackBase   = 60 * time.Second
	pollFallbackJitter = 0.2
	pollFallbackFloor  = 30 * time.Second
)

// Backoff is the documented transport retry schedule: Next returns the delay
// before attempt n as min(Base×Factorⁿ, Cap) ±Jitter. The zero value uses the
// DESIGN §13 defaults (1s ×2 cap 60s ±20%). Reset returns to the base delay
// after a success. Not safe for concurrent use; each loop owns its own.
type Backoff struct {
	Base    time.Duration  // first delay; 0 ⇒ 1s
	Factor  float64        // per-attempt growth; 0 ⇒ ×2
	Cap     time.Duration  // ceiling before jitter; 0 ⇒ 60s
	Jitter  float64        // symmetric fraction; 0 ⇒ ±20% (use a negative value for none)
	Rand    func() float64 // [0,1) source; nil ⇒ math/rand (injected for deterministic tests)
	attempt int
}

// Next returns the delay to wait before the next retry and advances the
// attempt counter.
func (b *Backoff) Next() time.Duration {
	base, factor, cap_, jitter := b.Base, b.Factor, b.Cap, b.Jitter
	if base <= 0 {
		base = backoffBase
	}
	if factor <= 0 {
		factor = backoffFactor
	}
	if cap_ <= 0 {
		cap_ = backoffCap
	}
	if jitter == 0 {
		jitter = backoffJitter
	} else if jitter < 0 {
		jitter = 0
	}
	d := float64(base) * math.Pow(factor, float64(b.attempt))
	if d > float64(cap_) {
		d = float64(cap_)
	}
	b.attempt++
	return time.Duration(d * jitterScale(jitter, b.Rand))
}

// Attempt reports how many delays have been handed out since the last Reset.
func (b *Backoff) Attempt() int { return b.attempt }

// Reset returns the schedule to the base delay (call after a success).
func (b *Backoff) Reset() { b.attempt = 0 }

// jitterScale returns a multiplier in [1-j, 1+j).
func jitterScale(j float64, rnd func() float64) float64 {
	if j <= 0 {
		return 1
	}
	if rnd == nil {
		rnd = rand.Float64
	}
	return 1 - j + 2*j*rnd()
}

// PollFallbackInterval returns one jittered poll-fallback wait: 60s ±20%,
// floored at 30s (DESIGN §13). rnd may be nil (math/rand) or injected for
// deterministic tests.
func PollFallbackInterval(rnd func() float64) time.Duration {
	d := time.Duration(float64(pollFallbackBase) * jitterScale(pollFallbackJitter, rnd))
	if d < pollFallbackFloor {
		d = pollFallbackFloor
	}
	return d
}

// onInboxPullTimeout bounds the standalone OnInbox pull (a nudge arriving
// outside a Run loop still terminates).
const onInboxPullTimeout = 30 * time.Second

// Syncer is the sync driver over an injected Transport (DESIGN §6 receive/
// notify flow): Tick is the one-shot push+pull a shared watch/dev tick or the
// TUI SyncInbox closure invokes (non-resident mode — no dedicated interval,
// no daemon, P4/P23); OnInbox is the SSE-nudge-triggered pull (resident
// primary); Run is the resident loop owning the nudge subscription and the
// poll fallback, every goroutine ctx-cancelled (VAL-QUEUE-008).
type Syncer struct {
	store *Store
	t     Transport

	// mu single-flights sync work: a tick and a nudge pull never interleave.
	mu sync.Mutex

	// Rand seeds the jitter of both schedules; nil ⇒ math/rand.
	rnd func() float64
}

// NewSyncer builds a Syncer over the store and the injected spine transport.
func NewSyncer(store *Store, t Transport) *Syncer {
	return &Syncer{store: store, t: t}
}

// SetRand injects a deterministic jitter source (tests).
func (y *Syncer) SetRand(rnd func() float64) { y.rnd = rnd }

// Tick runs ONE sync tick (P7, VAL-QUEUE-005): one coalesced Transport.Push
// when the outbox has records, then one Transport.Pull(since=cursor). Acked
// records leave the outbox and join their thread's sequenced flow
// (VAL-QUEUE-001); on failure everything queued stays queued — never shed,
// never lost (VAL-QUEUE-006) — and the next tick retries.
func (y *Syncer) Tick(ctx context.Context) error {
	y.mu.Lock()
	defer y.mu.Unlock()
	pushErr := y.flushLocked(ctx)
	pullErr := y.pullLocked(ctx)
	return errors.Join(pushErr, pullErr)
}

// flushLocked pushes the outbox snapshot as one coalesced batch and applies
// whatever acks came back (partial acks on error are still applied — those
// records are delivered; the rest stay queued).
func (y *Syncer) flushLocked(ctx context.Context) error {
	batch := y.store.outboxSnapshot()
	if len(batch) == 0 {
		return nil
	}
	acks, err := y.t.Push(ctx, batch)
	if len(acks) > 0 {
		if aerr := y.store.applyAcks(acks); aerr != nil && err == nil {
			err = aerr
		}
	}
	return err
}

// pullLocked issues the authoritative Pull(since=cursor), ingests the page,
// and advances the cursor to the server's next. The cursor advances even when
// some records were deduped or rejected (a poison line must not wedge the
// sync forever — the store's skip+log discipline owns per-record failures).
func (y *Syncer) pullLocked(ctx context.Context) error {
	msgs, next, err := y.t.Pull(ctx, y.store.Cursor())
	if err != nil {
		return err
	}
	var ingestErr error
	if len(msgs) > 0 {
		_, ingestErr = y.store.Ingest(msgs)
	}
	if aerr := y.store.AdvanceCursor(next); aerr != nil && ingestErr == nil {
		ingestErr = aerr
	}
	return ingestErr
}

// OnInbox implements NudgeSink (VAL-QUEUE-007): an SSE "inbox" nudge triggers
// an authoritative Pull(cursor) — pull-only; outbox flushes ride the ticks.
// The sinceHint is advisory (the pull cursor is authoritative, RES-16).
func (y *Syncer) OnInbox(int64) {
	ctx, cancel := context.WithTimeout(context.Background(), onInboxPullTimeout)
	defer cancel()
	y.mu.Lock()
	defer y.mu.Unlock()
	_ = y.pullLocked(ctx) // a failed nudge pull is retried by the next tick; pull is authoritative
}

// Run is resident mode (DESIGN §6, VAL-QUEUE-007/008): it owns exactly two
// goroutines — the SSE nudge subscription (event-driven primary) and the
// jittered poll fallback (60s ±20%, floor 30s; after a failure the retry wait
// follows the Backoff schedule instead) — both cancelled by ctx, and returns
// only after both exit. No new process, no un-owned goroutine (P4/P24).
func (y *Syncer) Run(ctx context.Context) error {
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		y.nudgeLoop(ctx)
	}()
	go func() {
		defer wg.Done()
		y.pollLoop(ctx)
	}()
	wg.Wait()
	return ctx.Err()
}

// nudgeLoop keeps the SSE subscription alive, reconnecting on the Backoff
// schedule after a drop (DESIGN §14 "SSE drop → auto-fall-back to pull;
// resume on reconnect"). The transport impl owns Last-Event-ID resume.
func (y *Syncer) nudgeLoop(ctx context.Context) {
	bo := Backoff{Rand: y.rnd}
	for {
		err := y.t.Nudge(ctx, "", sinkFunc(func(h int64) {
			y.mu.Lock()
			defer y.mu.Unlock()
			_ = y.pullLocked(ctx)
		}))
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			bo.Reset() // clean close: resubscribe promptly (still ≥ base delay)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(bo.Next()):
		}
	}
}

// pollLoop is the generous poll fallback between nudges; after a failed tick
// it retries on the exponential Backoff schedule until a tick succeeds
// (VAL-QUEUE-006), then returns to the fallback interval.
func (y *Syncer) pollLoop(ctx context.Context) {
	bo := Backoff{Rand: y.rnd}
	failing := false
	for {
		var wait time.Duration
		if failing {
			wait = bo.Next()
		} else {
			bo.Reset()
			wait = PollFallbackInterval(y.rnd)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
		failing = y.Tick(ctx) != nil
	}
}
