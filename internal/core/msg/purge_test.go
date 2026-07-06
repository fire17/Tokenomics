package msg

import (
	"context"
	"errors"
	"reflect"
	"sync"
	"testing"
	"time"
)

// chatRecTransport is a recording fake Transport + PurgeSignaler for the
// consent-gate and purge-signal contracts: it counts every call that reaches
// it (the gate must keep those counters at zero after a revoke, CHAT-019).
type chatRecTransport struct {
	mu     sync.Mutex
	pushes int
	pulls  int
	nudges int
	purges []PurgeScope

	purgeErr error // injected server-purge failure (retry path, CHAT-017)
}

func (f *chatRecTransport) Push(_ context.Context, batch []Message) ([]Ack, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pushes++
	acks := make([]Ack, len(batch))
	for i, m := range batch {
		acks[i] = Ack{ThreadID: m.ThreadID, ClientUUID: m.ClientUUID, Seq: int64(i + 1)}
	}
	return acks, nil
}

func (f *chatRecTransport) Pull(_ context.Context, since int64) ([]Message, int64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pulls++
	return nil, since, nil
}

func (f *chatRecTransport) Nudge(ctx context.Context, _ string, _ NudgeSink) error {
	f.mu.Lock()
	f.nudges++
	f.mu.Unlock()
	<-ctx.Done()
	return ctx.Err()
}

func (f *chatRecTransport) Purge(_ context.Context, scope PurgeScope) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.purgeErr != nil {
		return f.purgeErr
	}
	f.purges = append(f.purges, scope)
	return nil
}

func (f *chatRecTransport) counts() (pushes, pulls, nudges, purges int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.pushes, f.pulls, f.nudges, len(f.purges)
}

// seedChatTraffic grants consent and seeds one sent + one ingested message.
func seedChatTraffic(t *testing.T, s *Store) {
	t.Helper()
	grantChat(t, s)
	m, err := Chat("hello admin", AdminThread("dev-a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Send(m); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ingest([]Message{{
		SchemaVersion: CurrentSchemaVersion, Seq: 1, ThreadID: AdminThread("dev-a"),
		From: "admin", Kind: "chat", EnvelopeV: "1",
		Body: []byte(`{"text":"hello dev"}`), ClientUUID: "admin-m1",
	}}); err != nil {
		t.Fatal(err)
	}
}

// TestChat015_PurgeIsTwoPhase: Purge(chat) offline deletes local bodies
// synchronously and stamps LocalDoneAt with ServerAcked=false/CompletedAt=nil;
// the provable CompletedAt is stamped only on the (simulated) server ack
// (VAL-CHAT-015).
func TestChat015_PurgeIsTwoPhase(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	seedChatTraffic(t, s)

	receipt, err := s.Purge(PurgeChat)
	if err != nil {
		t.Fatal(err)
	}
	if receipt.LocalDoneAt.IsZero() {
		t.Fatal("LocalDoneAt not stamped by the synchronous local delete")
	}
	if receipt.ServerAcked || receipt.CompletedAt != nil {
		t.Fatalf("offline purge claims server erasure: acked=%v completed=%v", receipt.ServerAcked, receipt.CompletedAt)
	}
	if receipt.DeletedLocal != 2 {
		t.Fatalf("DeletedLocal = %d, want 2", receipt.DeletedLocal)
	}
	if got := s.Inbox(AdminThread("dev-a")); len(got) != 0 {
		t.Fatalf("local bodies survive the synchronous phase: %+v", got)
	}

	// Simulated server-purge ack (phase two).
	acked, err := s.MarkServerPurged()
	if err != nil {
		t.Fatal(err)
	}
	if !acked.ServerAcked || acked.CompletedAt == nil {
		t.Fatalf("ack did not stamp the provable receipt: %+v", acked)
	}
	if s.PurgeIntent() != "" {
		t.Fatalf("intent survives the ack: %q", s.PurgeIntent())
	}
}

// TestChat016_OfflineRevokePersistsDurablePurgeIntent: an offline revoke sets
// Index.PurgeIntent=chat, which survives the revoke AND a consent re-grant;
// on the next reconnect the purge signal fires even while messaging is
// disabled (exempt from the transport no-op), after which ServerAcked and
// CompletedAt are stamped (VAL-CHAT-016).
func TestChat016_OfflineRevokePersistsDurablePurgeIntent(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	seedChatTraffic(t, s)

	// Revoke OFFLINE: the DESIGN §10 sequence — consent flip + local purge.
	if err := s.SetChatConsent(false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Purge(PurgeChat); err != nil {
		t.Fatal(err)
	}
	if s.PurgeIntent() != PurgeChat {
		t.Fatalf("intent after offline revoke = %q, want %q", s.PurgeIntent(), PurgeChat)
	}

	// The intent survives a consent re-grant (it is NOT cleared by re-enabling).
	if err := s.SetChatConsent(true); err != nil {
		t.Fatal(err)
	}
	if s.PurgeIntent() != PurgeChat {
		t.Fatal("re-enabling consent cleared the durable purge intent")
	}
	// …and survives a restart (it is index-persisted).
	s2, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	if s2.PurgeIntent() != PurgeChat {
		t.Fatal("restart cleared the durable purge intent")
	}

	// Back to disabled — the reconnect must fire the signal even so.
	if err := s2.SetChatConsent(false); err != nil {
		t.Fatal(err)
	}
	tr := &chatRecTransport{}
	acked, err := FirePurgeIntent(context.Background(), s2, tr)
	if err != nil || !acked {
		t.Fatalf("reconnect purge signal: acked=%v err=%v", acked, err)
	}
	if _, _, _, purges := tr.counts(); purges != 1 {
		t.Fatalf("purge signal not sent on reconnect: %d", purges)
	}
	state := s2.PurgeState()
	if state == nil || !state.ServerAcked || state.CompletedAt == nil {
		t.Fatalf("receipt not completed after the acked signal: %+v", state)
	}
	if s2.PurgeIntent() != "" {
		t.Fatal("intent not cleared by the server ack")
	}
}

// TestChat017_PurgeIsIdempotentAndIntentRetries: a second Purge for the same
// scope is a no-op that neither errors nor alters the stamped receipt, and an
// unacked PurgeIntent is retried on reconnect until acked (VAL-CHAT-017, P15).
func TestChat017_PurgeIsIdempotentAndIntentRetries(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	seedChatTraffic(t, s)

	first, err := s.Purge(PurgeChat)
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.Purge(PurgeChat)
	if err != nil {
		t.Fatalf("second purge errored: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("second purge altered the receipt:\nfirst  %+v\nsecond %+v", first, second)
	}

	// Failed server signal: the intent stays and is retried until acked.
	failing := &chatRecTransport{purgeErr: errors.New("server unreachable")}
	if acked, _ := FirePurgeIntent(context.Background(), s, failing); acked {
		t.Fatal("failed purge signal reported acked")
	}
	if s.PurgeIntent() != PurgeChat {
		t.Fatal("failed signal dropped the durable intent")
	}
	working := &chatRecTransport{}
	if acked, err := FirePurgeIntent(context.Background(), s, working); !acked || err != nil {
		t.Fatalf("retry not acked: %v %v", acked, err)
	}
	// A further fire is a no-op (idempotent ack, receipt unchanged).
	stamped := s.PurgeState()
	if acked, err := FirePurgeIntent(context.Background(), s, working); acked || err != nil {
		t.Fatalf("post-ack fire: acked=%v err=%v, want no-op", acked, err)
	}
	if !reflect.DeepEqual(stamped, s.PurgeState()) {
		t.Fatal("post-ack fire re-stamped the receipt")
	}
}

// TestChat019_RevokeMakesTransportNoOpExceptPurge: after a consent revoke the
// gated Transport records NO Push/Pull/Nudge activity — while the server-purge
// signal (the separate PurgeSignaler seam) still fires (VAL-CHAT-019,
// DESIGN §10).
func TestChat019_RevokeMakesTransportNoOpExceptPurge(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	seedChatTraffic(t, s) // grants consent + queues one outbox record

	tr := &chatRecTransport{}
	gated := GateTransport(s, tr)
	syncer := NewSyncer(s, gated)

	// Sanity: while granted, a tick DOES reach the transport.
	if err := syncer.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if pushes, pulls, _, _ := tr.counts(); pushes != 1 || pulls != 1 {
		t.Fatalf("granted tick: pushes=%d pulls=%d, want 1/1", pushes, pulls)
	}

	// Revoke: run the full DESIGN §10 sequence, then drive ticks + a nudge
	// subscribe — NOTHING may reach the transport.
	if err := s.SetChatConsent(false); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Purge(PurgeChat); err != nil {
		t.Fatal(err)
	}
	// Re-queue a would-be send at the raw layer to prove Push stays silent
	// even with work visibly queued. (Enqueue itself refuses after revoke —
	// that is CHAT-020's half; here we only need the wire silent.)
	if _, err := s.Enqueue(Message{
		ThreadID: PeerThread("dev-a", "dev-b"), Kind: "share",
		EnvelopeV: "1", Body: []byte(`{"recs":[{"id":"x","title":"t","description":"d","effective_multiplier":1.2}]}`),
	}); err != nil {
		// A share may legitimately fail validation here; the outbox being
		// empty still proves Push silence below.
		t.Logf("requeue note: %v", err)
	}

	basePush, basePull, baseNudge, _ := tr.counts()
	for i := 0; i < 3; i++ {
		if err := syncer.Tick(context.Background()); err != nil {
			t.Fatalf("revoked tick %d: %v", i, err)
		}
	}
	nctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	_ = gated.Nudge(nctx, "", sinkFunc(func(int64) {}))
	cancel()

	pushes, pulls, nudges, _ := tr.counts()
	if pushes != basePush || pulls != basePull || nudges != baseNudge {
		t.Fatalf("revoked transport saw traffic: push %d→%d pull %d→%d nudge %d→%d",
			basePush, pushes, basePull, pulls, baseNudge, nudges)
	}

	// The ONE exception: the purge signal still fires while disabled.
	if acked, err := FirePurgeIntent(context.Background(), s, tr); !acked || err != nil {
		t.Fatalf("purge signal blocked by the revoke gate: acked=%v err=%v", acked, err)
	}
	if _, _, _, purges := tr.counts(); purges != 1 {
		t.Fatalf("purge signals = %d, want exactly 1", purges)
	}
}
