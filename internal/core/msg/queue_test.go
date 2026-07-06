package msg

import (
	"fmt"
	"testing"
	"time"
)

// W-MSG-QUEUE outbox/dedupe invariants (VAL-QUEUE-002/003/004): chat is never
// shed at the cap, duplicate delivery is an idempotent no-op, and the dedupe
// ring is bounded with LRU eviction.

// VAL-QUEUE-002: at the outbox cap a chat Enqueue REFUSES with an explicit
// error — the message is not stored, and no previously queued message is
// evicted (chat-never-shed, the hard invariant contrasting telemetry
// FIFO-shed). The cap is a store field (like the sibling bound knobs) so the
// mechanism is exercised without 1000 fixture writes; production runs the
// 1000 default (pinned by TestStoreBounds_ProductionDefaults).
func TestQueue_OutboxCapRefusesChatNeverSheds(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	s.outboxCap = 4
	thread := AdminThread("dev1")

	var queued []string
	for i := 0; i < 4; i++ {
		u, err := s.Enqueue(outboundMsg(thread, fmt.Sprintf("q%d", i)))
		if err != nil {
			t.Fatalf("enqueue %d under cap: %v", i, err)
		}
		queued = append(queued, u)
	}

	// The next chat send at cap refuses explicitly…
	_, err = s.Enqueue(outboundMsg(thread, "one too many"))
	if err == nil {
		t.Fatal("Enqueue at cap must return an explicit error (never silently drop)")
	}
	if want := "outbox at cap"; !contains(err.Error(), want) {
		t.Errorf("cap error %q does not name the cap (%q)", err, want)
	}

	// …the refused message was NOT stored…
	out := s.Outbox()
	if len(out) != 4 {
		t.Fatalf("outbox after refusal = %d records, want 4", len(out))
	}
	for _, m := range s.Inbox(thread) {
		if string(m.Body) != "" && contains(string(m.Body), "one too many") {
			t.Error("refused message found in the store")
		}
	}

	// …and every previously queued message survived (no FIFO shed).
	got := map[string]bool{}
	for _, m := range out {
		got[m.ClientUUID] = true
	}
	for i, u := range queued {
		if !got[u] {
			t.Errorf("queued message %d (%s) was evicted by the refused send — shed is forbidden", i, u)
		}
	}

	// Production default is the documented 1000.
	if defaultOutboxCap != 1000 {
		t.Errorf("defaultOutboxCap = %d, want 1000", defaultOutboxCap)
	}
}

// VAL-QUEUE-003: at-least-once delivery — ingesting the same message twice is
// an idempotent no-op: the second call reports applied == 0, exactly one
// record is stored, and msg_dedupe_hit_total increments.
func TestQueue_DuplicateDeliveryIdempotent(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	thread := PeerThread("a", "b")
	m := inboundMsg(thread, 1, time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC))

	applied, err := s.Ingest([]Message{m})
	if err != nil || applied != 1 {
		t.Fatalf("first ingest applied=%d err=%v, want 1/nil", applied, err)
	}
	h0 := s.Health()

	// Replay the exact delivery (same client_uuid AND same seq).
	applied, err = s.Ingest([]Message{m})
	if err != nil {
		t.Fatal(err)
	}
	if applied != 0 {
		t.Errorf("duplicate ingest applied = %d, want 0", applied)
	}
	if got := len(s.Inbox(thread)); got != 1 {
		t.Errorf("store holds %d records after replay, want 1", got)
	}
	if h := s.Health(); h.DedupeHitTotal != h0.DedupeHitTotal+1 {
		t.Errorf("msg_dedupe_hit_total %d → %d, want +1", h0.DedupeHitTotal, h.DedupeHitTotal)
	}

	// A replay with the same client_uuid on a DIFFERENT thread (cross-thread
	// re-delivery) is also a no-op — the UUID ring catches it.
	m2 := m
	m2.ThreadID = AdminThread("a")
	applied, err = s.Ingest([]Message{m2})
	if err != nil {
		t.Fatal(err)
	}
	if applied != 0 {
		t.Errorf("cross-thread uuid replay applied = %d, want 0", applied)
	}
}

// VAL-QUEUE-004: the SeenUUIDs dedupe ring stays ≤ 4096 under an overflow of
// distinct UUIDs, evicting oldest-first (LRU insertion order).
func TestQueue_SeenUUIDRingBoundedLRU(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	const overflow = seenRingCap + 150
	at := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	batch := make([]Message, 0, overflow)
	for i := 1; i <= overflow; i++ {
		m := inboundMsg(AdminThread("dev1"), int64(i), at)
		m.ClientUUID = fmt.Sprintf("ring-%05d", i)
		batch = append(batch, m)
	}
	applied, err := s.Ingest(batch)
	if err != nil {
		t.Fatal(err)
	}
	if applied != overflow {
		t.Fatalf("applied = %d, want %d (distinct messages all apply)", applied, overflow)
	}

	s.mu.RLock()
	ringLen := len(s.idx.SeenUUIDs)
	oldest := s.idx.SeenUUIDs[0]
	newest := s.idx.SeenUUIDs[ringLen-1]
	_, evictedPresent := s.seenSet["ring-00001"]
	_, keptPresent := s.seenSet[fmt.Sprintf("ring-%05d", overflow)]
	s.mu.RUnlock()

	if ringLen > seenRingCap {
		t.Fatalf("ring grew to %d, cap is %d", ringLen, seenRingCap)
	}
	if evictedPresent {
		t.Error("oldest UUID ring-00001 still present — eviction must be oldest-first")
	}
	if !keptPresent {
		t.Error("newest UUID missing from the ring")
	}
	if want := fmt.Sprintf("ring-%05d", overflow-seenRingCap+1); oldest != want {
		t.Errorf("ring head = %s, want %s (the %d oldest evicted)", oldest, want, overflow-seenRingCap)
	}
	if want := fmt.Sprintf("ring-%05d", overflow); newest != want {
		t.Errorf("ring tail = %s, want %s", newest, want)
	}
}

// contains is a tiny strings.Contains alias avoiding an extra import churn in
// this file's hot-edit zone.
func contains(s, sub string) bool {
	return len(sub) <= len(s) && (sub == "" || indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}
