package msg

import (
	"context"
	"time"
)

// This file is the consent side of the transport (W-MSG-CHAT, DESIGN §10,
// CHAT-016/019): the revoke no-op gate around the sync driver's Transport and
// the one teardown call the gate can never block — the server-purge signal.

// PurgeSignaler carries the server-side erasure signal (phase two of the
// two-phase purge, CHAT-015/016). It is deliberately a SEPARATE seam from
// Transport: the consent gate wraps Transport, so keeping the purge signal
// outside it makes the teardown exemption STRUCTURAL — a revoked scope
// silences Push/Pull/Nudge but cannot silence the purge (the one send a
// revoke does not block, DESIGN §10).
type PurgeSignaler interface {
	Purge(ctx context.Context, scope PurgeScope) error
}

// FirePurgeIntent fires the durable pending purge intent (if any) through ps
// and stamps the provable receipt on success (ServerAcked + CompletedAt,
// PurgeIntent cleared). On failure the intent simply survives for the next
// reconnect — retried until acked, never dropped (CHAT-016/017). The DI sync
// loop calls this every tick/reconnect, BEFORE the consent gate can no-op the
// rest of the tick. acked reports whether the server acknowledged this call.
func FirePurgeIntent(ctx context.Context, store *Store, ps PurgeSignaler) (acked bool, err error) {
	intent := store.PurgeIntent()
	if intent == "" || ps == nil {
		return false, nil
	}
	if err := ps.Purge(ctx, intent); err != nil {
		return false, err // durable intent stays; retried on the next reconnect
	}
	if _, err := store.MarkServerPurged(); err != nil {
		return true, err
	}
	return true, nil
}

// gateRecheckInterval is how often a parked/streaming gate re-reads the
// consent state. Consent flips are rare human actions; 1s makes the flip feel
// immediate at negligible cost.
const gateRecheckInterval = time.Second

// ConsentGate wraps a Transport with the chat-scope gate (CHAT-019): while
// the scope is not granted (never-granted default or revoked), Push, Pull,
// and Nudge are NO-OPS — nothing reaches the wrapped transport, so the wire
// goes quiet the moment consent is revoked. The DI layer wraps the real
// transport in this gate before handing it to the Syncer; the purge signal
// rides the separate PurgeSignaler seam and is therefore exempt by
// construction.
type ConsentGate struct {
	store *Store
	tr    Transport
}

// GateTransport wraps tr with the store's chat-consent gate.
func GateTransport(store *Store, tr Transport) *ConsentGate {
	return &ConsentGate{store: store, tr: tr}
}

func (g *ConsentGate) enabled() bool {
	granted, set := g.store.ChatConsent()
	return set && granted
}

// Push forwards the batch only while consent is granted; otherwise it is a
// silent no-op (records stay queued locally — nothing is shed, nothing is
// sent).
func (g *ConsentGate) Push(ctx context.Context, batch []Message) ([]Ack, error) {
	if !g.enabled() {
		return nil, nil
	}
	return g.tr.Push(ctx, batch)
}

// Pull forwards only while consent is granted; otherwise it reports a
// no-change tick without touching the wire.
func (g *ConsentGate) Pull(ctx context.Context, since int64) ([]Message, int64, error) {
	if !g.enabled() {
		return nil, since, nil
	}
	return g.tr.Pull(ctx, since)
}

// Nudge subscribes the wrapped stream only while consent is granted. While
// not granted it PARKS (no subscription exists — the SSE side of the wire is
// quiet), waking on ctx cancellation or a consent grant. A revoke while
// subscribed cancels the live stream within one recheck interval; the caller's
// reconnect loop then re-enters the park state through this same gate.
func (g *ConsentGate) Nudge(ctx context.Context, lastEventID string, sink NudgeSink) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		if g.enabled() {
			sctx, cancel := context.WithCancel(ctx)
			stop := make(chan struct{})
			go func() { // owned watcher (P24): kills the stream the moment consent is revoked
				defer cancel()
				for {
					select {
					case <-stop:
						return
					case <-sctx.Done():
						return
					case <-time.After(gateRecheckInterval):
						if !g.enabled() {
							return
						}
					}
				}
			}()
			err := g.tr.Nudge(sctx, lastEventID, sink)
			close(stop)
			cancel()
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if g.enabled() {
				return err // genuine stream end — the caller's backoff owns the resubscribe
			}
			continue // revoked mid-stream → park below
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(gateRecheckInterval):
		}
	}
}
