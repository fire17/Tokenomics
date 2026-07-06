package msg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"
	"time"
)

// W-MSG-QUEUE sync-driver evidence (VAL-QUEUE-001/005/006/007/008): the
// offline outbox drains on reconnect through the injected transport, each
// tick is one coalesced Push + one since=N Pull, failures never lose or shed
// queued chat, the documented backoff/poll schedules hold, an SSE nudge
// triggers an authoritative pull, and resident mode owns every goroutine.

// fakeTransport is the injected flaky spine transport (assignment setup): it
// can fail (offline), recover, echo pushed messages back on Pull (the real
// server returns the caller's own messages in its threads), and instrument
// every call.
type fakeTransport struct {
	mu       sync.Mutex
	failing  bool
	pushes   [][]Message      // every Push batch received
	pulls    []int64          // every Pull since cursor received
	inbox    []Message        // extra inbound the "server" holds (seq-stamped)
	echo     bool             // include acked pushes in Pull responses
	seq      int64            // server-authoritative seq assigner (monotonic)
	acked    map[string]int64 // client_uuid → assigned seq (server dedupe)
	ackedMsg []Message        // acked pushes, seq-stamped (for echo)

	nudgeSubscribed chan struct{} // closed on first Nudge subscribe
	nudgeOnce       sync.Once
}

func newFakeTransport() *fakeTransport {
	return &fakeTransport{
		acked:           make(map[string]int64),
		nudgeSubscribed: make(chan struct{}),
	}
}

func (f *fakeTransport) setFailing(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.failing = v
}

func (f *fakeTransport) Push(_ context.Context, batch []Message) ([]Ack, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushes = append(f.pushes, batch)
	if f.failing {
		return nil, errors.New("fake transport: server unreachable")
	}
	var acks []Ack
	for _, m := range batch {
		if s, ok := f.acked[m.ClientUUID]; ok { // at-least-once: server dedupes on client_uuid
			acks = append(acks, Ack{ThreadID: m.ThreadID, ClientUUID: m.ClientUUID, Seq: s})
			continue
		}
		f.seq++
		f.acked[m.ClientUUID] = f.seq
		mm := m
		mm.Seq = f.seq
		f.ackedMsg = append(f.ackedMsg, mm)
		acks = append(acks, Ack{ThreadID: m.ThreadID, ClientUUID: m.ClientUUID, Seq: f.seq})
	}
	return acks, nil
}

func (f *fakeTransport) Pull(_ context.Context, since int64) ([]Message, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulls = append(f.pulls, since)
	if f.failing {
		return nil, 0, errors.New("fake transport: server unreachable")
	}
	all := append([]Message{}, f.inbox...)
	if f.echo {
		all = append(all, f.ackedMsg...)
	}
	var page []Message
	next := since
	for _, m := range all {
		if m.Seq > since {
			page = append(page, m)
		}
		if m.Seq > next {
			next = m.Seq
		}
	}
	return page, next, nil
}

func (f *fakeTransport) Nudge(ctx context.Context, _ string, _ NudgeSink) error {
	f.nudgeOnce.Do(func() { close(f.nudgeSubscribed) })
	<-ctx.Done()
	return ctx.Err()
}

func (f *fakeTransport) counts() (pushes, pulls int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.pushes), len(f.pulls)
}

// outboundMsg builds a valid chat message for Enqueue (Enqueue stamps
// schema/envelope/uuid/at).
func outboundMsg(threadID, text string) Message {
	body, _ := json.Marshal(SealedBody{Text: text})
	return Message{ThreadID: threadID, From: "me", Kind: "chat", Body: body}
}

// VAL-QUEUE-001: an offline send is appended to the local outbox NDJSON and
// delivered via Transport.Push on the next successful sync; the ack drops it
// from the outbox and it joins its thread's sequenced flow. The pull echoing
// our own message back is an idempotent no-op (the ack seeded the dedupe
// ring), so exactly one record exists.
func TestSync_OfflineQueueDrainsOnReconnect(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	ft := newFakeTransport()
	ft.echo = true
	ft.setFailing(true)
	y := NewSyncer(s, ft)
	thread := AdminThread("dev1")

	// Offline send: queued locally, sitting in the outbox.
	uuid, err := s.Enqueue(outboundMsg(thread, "hello while offline"))
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Outbox(); len(got) != 1 || got[0].ClientUUID != uuid {
		t.Fatalf("outbox = %d records, want the queued send", len(got))
	}
	if err := y.Tick(context.Background()); err == nil {
		t.Fatal("tick against a down transport must error")
	}
	if got := s.Outbox(); len(got) != 1 {
		t.Fatalf("after failed tick outbox = %d records, want 1 (still queued — never lost)", len(got))
	}

	// Reconnect: the next tick drains the queue.
	ft.setFailing(false)
	if err := y.Tick(context.Background()); err != nil {
		t.Fatalf("tick after recovery: %v", err)
	}
	if got := s.Outbox(); len(got) != 0 {
		t.Fatalf("after reconnect outbox = %d records, want 0 (drained)", len(got))
	}
	// Push was called with the queued message.
	ft.mu.Lock()
	var pushedIt bool
	for _, b := range ft.pushes {
		for _, m := range b {
			if m.ClientUUID == uuid {
				pushedIt = true
			}
		}
	}
	ft.mu.Unlock()
	if !pushedIt {
		t.Error("queued message was never handed to Transport.Push")
	}
	// The ack landed it in its thread with the server seq…
	inThread := s.InboxSince(thread, 0)
	if len(inThread) != 1 || inThread[0].ClientUUID != uuid || inThread[0].Seq < 1 {
		t.Fatalf("thread after ack = %+v, want the acked message with server seq ≥ 1", inThread)
	}
	// …and the pull echo of our own message did NOT create a second record.
	if got := len(s.Inbox(thread)); got != 1 {
		t.Errorf("thread has %d records after echo pull, want 1 (client_uuid dedupe)", got)
	}
	if h := s.Health(); h.DedupeHitTotal < 1 {
		t.Errorf("msg_dedupe_hit_total = %d, want ≥ 1 (own-echo deduped)", h.DedupeHitTotal)
	}
}

// VAL-QUEUE-005: one tick = exactly one coalesced Transport.Push (the whole
// outbox in one batch) and exactly one Transport.Pull with the correct since
// cursor; a 304/no-change response (nil, since, nil) fetches zero new
// messages and moves nothing.
func TestSync_TickOneCoalescedPushOnePull(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	ft := newFakeTransport()
	// The server also holds a peer message to hand back on the pull.
	peerAt := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	ft.seq = 10
	ft.inbox = []Message{inboundMsg(AdminThread("dev1"), 7, peerAt)}
	y := NewSyncer(s, ft)

	for i := 0; i < 3; i++ {
		if _, err := s.Enqueue(outboundMsg(AdminThread("dev1"), fmt.Sprintf("m%d", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := y.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	pushes, pulls := ft.counts()
	if pushes != 1 || pulls != 1 {
		t.Fatalf("tick made %d Push / %d Pull calls, want exactly 1 + 1 (coalesced, P7)", pushes, pulls)
	}
	ft.mu.Lock()
	batchLen, since0 := len(ft.pushes[0]), ft.pulls[0]
	ft.mu.Unlock()
	if batchLen != 3 {
		t.Errorf("coalesced Push batch = %d messages, want all 3", batchLen)
	}
	if since0 != 0 {
		t.Errorf("first Pull since = %d, want 0 (the fresh store cursor)", since0)
	}
	// The cursor advanced to the server's next (max seq the server returned:
	// 3 acks 11..13 are outbox-side; the pull page next reflects inbox seq 7
	// plus nothing echoed → next=7).
	if c := s.Cursor(); c != 7 {
		t.Fatalf("cursor after tick = %d, want 7 (server next)", c)
	}

	// Second tick: empty outbox ⇒ no Push at all; Pull carries the advanced
	// cursor; the 304-equivalent (no change) response fetches zero messages.
	before := len(s.Inbox(AdminThread("dev1")))
	if err := y.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	pushes, pulls = ft.counts()
	if pushes != 1 || pulls != 2 {
		t.Fatalf("second tick made %d/%d cumulative Push/Pull, want 1/2 (no outbox ⇒ no Push)", pushes, pulls)
	}
	ft.mu.Lock()
	since1 := ft.pulls[1]
	ft.mu.Unlock()
	if since1 != 7 {
		t.Errorf("second Pull since = %d, want the advanced cursor 7", since1)
	}
	if after := len(s.Inbox(AdminThread("dev1"))); after != before {
		t.Errorf("no-change pull re-fetched messages: %d → %d records", before, after)
	}
	if c := s.Cursor(); c != 7 {
		t.Errorf("cursor moved on a no-change pull: %d", c)
	}
}

// VAL-QUEUE-006: transport failure/5xx keeps every queued message across
// retries (no loss, no shed) and delivery succeeds on recovery, exactly once.
func TestSync_FailureKeepsQueuedAndRetriesWithoutLoss(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	ft := newFakeTransport()
	ft.setFailing(true)
	y := NewSyncer(s, ft)

	var uuids []string
	for i := 0; i < 5; i++ {
		u, err := s.Enqueue(outboundMsg(PeerThread("me", "peer"), fmt.Sprintf("q%d", i)))
		if err != nil {
			t.Fatal(err)
		}
		uuids = append(uuids, u)
	}
	// Several failing retries: the queue is intact after each.
	for attempt := 0; attempt < 3; attempt++ {
		if err := y.Tick(context.Background()); err == nil {
			t.Fatal("tick must fail while the transport is down")
		}
		if got := len(s.Outbox()); got != 5 {
			t.Fatalf("retry %d: outbox = %d, want 5 (no loss, no shed)", attempt, got)
		}
	}
	// Recovery: everything delivers, exactly once each (server dedupe by
	// client_uuid makes re-pushes idempotent).
	ft.setFailing(false)
	if err := y.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := len(s.Outbox()); got != 0 {
		t.Fatalf("outbox after recovery = %d, want 0", got)
	}
	ft.mu.Lock()
	defer ft.mu.Unlock()
	if len(ft.acked) != 5 {
		t.Fatalf("server acked %d distinct messages, want 5", len(ft.acked))
	}
	for _, u := range uuids {
		if _, ok := ft.acked[u]; !ok {
			t.Errorf("message %s never delivered", u)
		}
	}
}

// VAL-QUEUE-006 (schedule): the documented backoff is exponential base 1s ×2
// capped at 60s with ±20% jitter. With a pinned midpoint jitter source the
// exact sequence is 1s,2s,4s,…,60s,60s; the jitter bounds hold at the rand
// extremes; Reset returns to base.
func TestBackoff_Schedule(t *testing.T) {
	mid := func() float64 { return 0.5 } // midpoint ⇒ jitter multiplier exactly 1.0
	b := Backoff{Rand: mid}
	want := []time.Duration{
		1 * time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
		16 * time.Second, 32 * time.Second, 60 * time.Second, 60 * time.Second,
	}
	for i, w := range want {
		if got := b.Next(); got != w {
			t.Errorf("attempt %d = %v, want %v (base 1s ×2 cap 60s)", i, got, w)
		}
	}
	b.Reset()
	if got := b.Next(); got != 1*time.Second {
		t.Errorf("after Reset first delay = %v, want 1s", got)
	}

	// Jitter bounds: ±20% around the deterministic value.
	lo := Backoff{Rand: func() float64 { return 0 }}
	if got := lo.Next(); got != 800*time.Millisecond {
		t.Errorf("rand=0 first delay = %v, want 800ms (−20%%)", got)
	}
	hi := Backoff{Rand: func() float64 { return 0.999999 }}
	if got := hi.Next(); got < 1199*time.Millisecond || got > 1200*time.Millisecond {
		t.Errorf("rand→1 first delay = %v, want ≈1200ms (+20%%)", got)
	}
}

// VAL-QUEUE-007 (schedule): the documented poll fallback is 60s ±20% jitter
// with a 30s floor.
func TestPollFallbackInterval_JitterAndFloor(t *testing.T) {
	if got := PollFallbackInterval(func() float64 { return 0.5 }); got != 60*time.Second {
		t.Errorf("midpoint interval = %v, want 60s", got)
	}
	if got := PollFallbackInterval(func() float64 { return 0 }); got != 48*time.Second {
		t.Errorf("rand=0 interval = %v, want 48s (−20%%)", got)
	}
	if got := PollFallbackInterval(func() float64 { return 0.999999 }); got < 71*time.Second || got > 72*time.Second {
		t.Errorf("rand→1 interval = %v, want ≈72s (+20%%)", got)
	}
	for i := 0; i < 200; i++ {
		if got := PollFallbackInterval(nil); got < pollFallbackFloor {
			t.Fatalf("interval %v under the 30s floor", got)
		}
	}
}

// VAL-QUEUE-007: an SSE inbox nudge (NudgeSink.OnInbox) triggers an
// authoritative Transport.Pull(cursor); the non-resident path spawns no
// dedicated poll goroutine — since=N polling piggybacks the EXISTING shared
// watch/dev tick, which invokes Tick through the TUI SyncInbox closure (the
// internal/tui watch.go:83 msgRefreshCmd path, pinned by messages_test.go).
func TestSync_NudgeTriggersPullAndNoDedicatedGoroutine(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	ft := newFakeTransport()
	ft.seq = 3
	ft.inbox = []Message{inboundMsg(AdminThread("dev1"), 3, time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC))}

	baseline := runtime.NumGoroutine()
	y := NewSyncer(s, ft)

	// The nudge is the event-driven primary: OnInbox ⇒ one Pull(cursor).
	var sink NudgeSink = y // the Syncer IS the NudgeSink
	sink.OnInbox(2)
	if _, pulls := ft.counts(); pulls != 1 {
		t.Fatalf("OnInbox issued %d pulls, want 1", pulls)
	}
	ft.mu.Lock()
	since := ft.pulls[0]
	ft.mu.Unlock()
	if since != 0 {
		t.Errorf("nudge pull since = %d, want the store cursor 0 (cursor is authoritative, not the hint)", since)
	}
	if got := len(s.Inbox(AdminThread("dev1"))); got != 1 {
		t.Errorf("nudge pull ingested %d messages, want 1", got)
	}

	// Non-resident mode (no Run): constructing and ticking the syncer spawns
	// NO goroutine — there is no dedicated interval; polling rides the shared
	// external tick that calls Tick.
	if err := y.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	if now := runtime.NumGoroutine(); now > baseline {
		t.Errorf("non-resident syncer grew goroutines %d → %d; polling must piggyback the shared tick, never a dedicated interval", baseline, now)
	}
}

// VAL-QUEUE-008: resident mode spawns no daemon — Run owns exactly its two
// goroutines (nudge subscription + poll fallback), both ctx-cancelled, and
// everything returns to baseline after cancel (leak-free; -race clean in the
// package run).
func TestSync_RunOwnedGoroutinesCancelCleanly(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	ft := newFakeTransport()
	y := NewSyncer(s, ft)

	baseline := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- y.Run(ctx) }()

	// The nudge subscription came up (owned goroutine #1 is live).
	select {
	case <-ft.nudgeSubscribed:
	case <-time.After(5 * time.Second):
		t.Fatal("Run never subscribed the nudge stream")
	}

	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("Run returned %v, want context.Canceled", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run did not return after ctx cancel")
	}

	// Every goroutine Run owned is gone.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		runtime.GC()
		if runtime.NumGoroutine() <= baseline {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("goroutines never returned to baseline %d (now %d) — leak (VAL-QUEUE-008)", baseline, runtime.NumGoroutine())
}
