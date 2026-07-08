package msg

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"
	"time"
)

// W-MSG-NOTIFY badge evidence (VAL-NOTIFY-002..005): the store-side unread
// machinery behind the TUI badge — O(1) reads off the cached index counters,
// the self-free Ingest/outbox-ack asymmetry, MarkRead monotonicity, and the
// compaction recompute edge where everything unread is pruned.

// VAL-NOTIFY-002: Unread() reads ONLY the index — proven with an instrumented
// store whose log map is emptied out from under it: were Unread scanning the
// log it would return zeros; the cached index counters keep answering.
func TestNotify_UnreadReadsOnlyTheIndex(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	if _, err := s.Ingest([]Message{
		inboundMsg(AdminThread("dev1"), 1, now.Add(-time.Hour)),
		inboundMsg(AdminThread("dev1"), 2, now.Add(-time.Hour)),
		inboundMsg(PeerThread("a", "b"), 1, now.Add(-time.Minute)),
	}); err != nil {
		t.Fatal(err)
	}

	// Instrument: rip the log out. Only the index remains readable.
	s.mu.Lock()
	s.records = nil
	s.mu.Unlock()

	b, err := s.Unread()
	if err != nil {
		t.Fatal(err)
	}
	if b.Total != 3 {
		t.Fatalf("Unread with an unreadable log = %d, want 3 (must read only the cached index counters)", b.Total)
	}
	if b.PerThread[AdminThread("dev1")] != 2 || b.PerThread[PeerThread("a", "b")] != 1 {
		t.Errorf("per-thread counters wrong: %+v", b.PerThread)
	}
}

// VAL-NOTIFY-002: Unread() stays under the 100 µs budget at cap — a store
// with many threads and cap-scale mass behind them answers from the
// index-resident counters.
func TestNotify_UnreadLatencyBudgetAtCap(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("wall-clock latency budget flakes on shared CI runners (live run 28895915235); enforced locally + pre-push")
	}
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	// 200 threads of index mass (the badge read is index-resident; the log
	// size behind the counters is irrelevant to it by construction).
	s.mu.Lock()
	for i := 0; i < 200; i++ {
		id := AdminThread(fmt.Sprintf("dev%03d", i))
		s.idx.Threads[id] = ThreadMeta{
			ID: id, Kind: "admin", ReadUpTo: 100, LastSeq: 1000,
			Unread: i % 7, UpdatedAt: now.Add(-time.Duration(i) * time.Minute),
		}
	}
	s.mu.Unlock()

	res := testing.Benchmark(func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if _, err := s.Unread(); err != nil {
				b.Fatal(err)
			}
		}
	})
	if ns := res.NsPerOp(); ns > 100_000 {
		t.Errorf("Unread() = %d ns/op at cap, exceeds the 100 µs budget (ADR-M6/DESIGN 13)", ns)
	} else {
		t.Logf("Unread() = %d ns/op at 200 threads (budget 100 µs)", ns)
	}
}

// VAL-NOTIFY-003: an own-sent message placed through the outbox-ack path
// (Enqueue → UpdateSeq on server ack) advances LastSeq/UpdatedAt but NEVER
// touches Unread; only an Ingest-applied inbound record with seq > ReadUpTo
// increments it (ADR-M6 self-free).
func TestNotify_OwnSentNeverIncrementsUnread(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	thread := AdminThread("dev1")
	body, _ := json.Marshal(SealedBody{Text: "my own words"})

	// Own send: outbox append (Seq forced 0) …
	uuid, err := s.Enqueue(Message{ThreadID: thread, From: "dev1", Kind: "chat", Body: body})
	if err != nil {
		t.Fatal(err)
	}
	badge, _ := s.Unread()
	if badge.Total != 0 {
		t.Fatalf("own Enqueue inflated Unread to %d, want 0", badge.Total)
	}
	// … then the server ack (the outbox-ack path assigns the real seq).
	if err := s.UpdateSeq(thread, 0, 7); err != nil {
		t.Fatal(err)
	}
	badge, _ = s.Unread()
	if badge.Total != 0 {
		t.Fatalf("outbox-ack inflated Unread to %d, want 0 (self-free)", badge.Total)
	}
	threads, _ := s.Threads()
	if len(threads) != 1 {
		t.Fatalf("want 1 thread, got %d", len(threads))
	}
	if threads[0].LastSeq != 7 {
		t.Errorf("ack should advance LastSeq to 7, got %d", threads[0].LastSeq)
	}
	if !threads[0].UpdatedAt.Equal(now) {
		t.Errorf("own send should advance UpdatedAt to the send stamp, got %v", threads[0].UpdatedAt)
	}
	_ = uuid

	// An inbound record above the cursor DOES count — exactly one.
	if _, err := s.Ingest([]Message{inboundMsg(thread, 8, now.Add(time.Minute))}); err != nil {
		t.Fatal(err)
	}
	badge, _ = s.Unread()
	if badge.Total != 1 || badge.PerThread[thread] != 1 {
		t.Fatalf("inbound above ReadUpTo should increment Unread by one, got %+v", badge)
	}
}

// VAL-NOTIFY-004: MarkRead advances ReadUpTo monotonically and is idempotent —
// an equal or lower uptoSeq is a no-op and the cursor never rewinds.
func TestNotify_MarkReadMonotonicIdempotent(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	thread := PeerThread("a", "b")
	if _, err := s.Ingest([]Message{
		inboundMsg(thread, 1, now), inboundMsg(thread, 2, now),
		inboundMsg(thread, 3, now), inboundMsg(thread, 4, now),
	}); err != nil {
		t.Fatal(err)
	}

	readUpTo := func() int64 {
		ts, _ := s.Threads()
		return ts[0].ReadUpTo
	}
	unread := func() int {
		b, _ := s.Unread()
		return b.Total
	}

	// Advance: cursor moves, unread recomputes.
	if err := s.MarkRead(thread, 3); err != nil {
		t.Fatal(err)
	}
	if readUpTo() != 3 || unread() != 1 {
		t.Fatalf("after MarkRead(3): ReadUpTo=%d unread=%d, want 3/1", readUpTo(), unread())
	}
	// Repeat (equal): idempotent no-op.
	if err := s.MarkRead(thread, 3); err != nil {
		t.Fatal(err)
	}
	if readUpTo() != 3 || unread() != 1 {
		t.Fatalf("repeat MarkRead(3) must be a no-op: ReadUpTo=%d unread=%d", readUpTo(), unread())
	}
	// Lower: never rewinds.
	if err := s.MarkRead(thread, 1); err != nil {
		t.Fatal(err)
	}
	if readUpTo() != 3 || unread() != 1 {
		t.Fatalf("lower MarkRead(1) must not rewind: ReadUpTo=%d unread=%d, want 3/1", readUpTo(), unread())
	}
	// Advance to LastSeq: unread clears.
	if err := s.MarkRead(thread, 4); err != nil {
		t.Fatal(err)
	}
	if readUpTo() != 4 || unread() != 0 {
		t.Fatalf("MarkRead(LastSeq): ReadUpTo=%d unread=%d, want 4/0", readUpTo(), unread())
	}
	// Unknown thread is an explicit error, not a silent cursor.
	if err := s.MarkRead("admin:ghost", 1); err == nil {
		t.Error("MarkRead on an unknown thread should error")
	}
}

// VAL-NOTIFY-005 (edge): pruning EVERY record above ReadUpTo yields Unread 0 —
// the badge never over-counts records compaction removed — while ReadUpTo is
// preserved (finding #9). The partial-survivor recompute is covered by
// TestCompaction_RetentionAndUnreadRecompute.
func TestNotify_CompactionPruningAllUnreadYieldsZero(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	thread := AdminThread("dev1")

	// Every message is unread (ReadUpTo stays 0) AND expired.
	old := fixed.Add(-s.retention - 48*time.Hour)
	if _, err := s.Ingest([]Message{
		inboundMsg(thread, 1, old), inboundMsg(thread, 2, old), inboundMsg(thread, 3, old),
	}); err != nil {
		t.Fatal(err)
	}
	badge, _ := s.Unread()
	if badge.Total != 3 {
		t.Fatalf("pre-compaction unread = %d, want 3", badge.Total)
	}

	ran, err := s.CompactIfNeeded()
	if err != nil || !ran {
		t.Fatalf("CompactIfNeeded = (%v, %v), want a run (expired records present)", ran, err)
	}

	badge, _ = s.Unread()
	if badge.Total != 0 {
		t.Errorf("Badge.Total = %d after pruning every unread record, want 0 (no over-count)", badge.Total)
	}
	if got := badge.PerThread[thread]; got != 0 {
		t.Errorf("per-thread unread = %d after prune, want 0", got)
	}
	if ts, _ := s.Threads(); len(ts) > 0 && ts[0].ReadUpTo != 0 {
		t.Errorf("ReadUpTo changed to %d across compaction, want 0 preserved (never rewound)", ts[0].ReadUpTo)
	}
}

// W-MSG-NOTIFY evidence: the msg_badge_recompute_ms gauge is sampled lazily in
// Health() and reflects the O(1) badge recompute cost (sub-millisecond).
func TestNotify_BadgeRecomputeGaugeSampledLazily(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }
	if _, err := s.Ingest([]Message{inboundMsg(AdminThread("dev1"), 1, now)}); err != nil {
		t.Fatal(err)
	}

	h := s.Health()
	if h.UnreadTotal != 1 {
		t.Errorf("msg_unread_total gauge = %d, want 1", h.UnreadTotal)
	}
	if h.BadgeRecomputeMS < 0 || h.BadgeRecomputeMS > 100 {
		t.Errorf("msg_badge_recompute_ms = %v, want a sane lazy sample (0..100ms)", h.BadgeRecomputeMS)
	}
	data, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"msg_unread_total", "msg_badge_recompute_ms"} {
		if !jsonHasKey(data, key) {
			t.Errorf("health JSON missing %q: %s", key, data)
		}
	}
}

func jsonHasKey(data []byte, key string) bool {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return false
	}
	_, ok := m[key]
	return ok
}
