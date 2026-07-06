package msg

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// TestStoreBounds_ProductionDefaults pins the DESIGN §8/§13 numbers so a test
// knob can never silently weaken the shipped bounds (VAL-MSG-014).
func TestStoreBounds_ProductionDefaults(t *testing.T) {
	if defaultPerThreadCap != 1000 {
		t.Errorf("per-thread cap = %d, want 1000", defaultPerThreadCap)
	}
	if defaultTotalCapBytes != 64<<20 {
		t.Errorf("total cap = %d, want 64 MB", defaultTotalCapBytes)
	}
	if defaultRetention != 90*24*time.Hour {
		t.Errorf("retention = %v, want 90d", defaultRetention)
	}
	if seenRingCap != 4096 {
		t.Errorf("dedupe ring cap = %d, want 4096", seenRingCap)
	}
}

// inboundMsg builds a server-stamped inbound message for compaction fixtures.
func inboundMsg(threadID string, seq int64, at time.Time) Message {
	body, _ := json.Marshal(SealedBody{Text: fmt.Sprintf("m%d", seq)})
	return Message{
		SchemaVersion: CurrentSchemaVersion,
		Seq:           seq,
		ThreadID:      threadID,
		From:          "peer",
		At:            at,
		Kind:          "chat",
		EnvelopeV:     "1",
		Body:          body,
		ClientUUID:    fmt.Sprintf("uuid-%s-%d", threadID, seq),
	}
}

// TestCompaction_PerThreadCap drives a thread past the per-thread cap and
// asserts threshold-triggered compaction prunes to the bound with an atomic
// log rewrite (VAL-MSG-014).
func TestCompaction_PerThreadCap(t *testing.T) {
	storePath := setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	s.perThreadCap = 40 // exercise the mechanism without 1000-record fixtures
	now := time.Now().UTC()
	thread := AdminThread("dev1")
	var batch []Message
	for i := 1; i <= 55; i++ {
		batch = append(batch, inboundMsg(thread, int64(i), now.Add(time.Duration(i)*time.Second)))
	}
	if applied, err := s.Ingest(batch); err != nil || applied != 55 {
		t.Fatalf("ingest: applied=%d err=%v", applied, err)
	}

	ran, err := s.CompactIfNeeded()
	if err != nil || !ran {
		t.Fatalf("CompactIfNeeded = (%v, %v), want compaction", ran, err)
	}
	inbox := s.Inbox(thread)
	if len(inbox) != 40 {
		t.Fatalf("thread has %d messages after compaction, want the 40 cap", len(inbox))
	}
	// The newest records survive; seq knowledge for dedupe is retained.
	if inbox[0].Seq != 16 || inbox[len(inbox)-1].Seq != 55 {
		t.Errorf("survivors are seq %d..%d, want 16..55 (newest kept)", inbox[0].Seq, inbox[len(inbox)-1].Seq)
	}
	// The on-disk log holds exactly the survivors (full atomic rewrite).
	if got := countLogLines(t, storePath); got != 40 {
		t.Errorf("log has %d lines after compaction, want 40", got)
	}
	// A second call is a no-op: thresholds are back under bounds.
	if ran, err := s.CompactIfNeeded(); err != nil || ran {
		t.Errorf("second CompactIfNeeded = (%v, %v), want no-op", ran, err)
	}
}

// TestCompaction_RetentionAndUnreadRecompute drives records past the 90-day
// retention and asserts expiry pruning, the monotonically-preserved ReadUpTo,
// and the per-thread Unread recompute from survivors (finding #9).
func TestCompaction_RetentionAndUnreadRecompute(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	fixed := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return fixed }
	thread := AdminThread("dev1")

	old := fixed.Add(-s.retention - 24*time.Hour) // expired
	fresh := fixed.Add(-time.Hour)
	if _, err := s.Ingest([]Message{
		inboundMsg(thread, 1, old),
		inboundMsg(thread, 2, old),
		inboundMsg(thread, 3, fresh),
		inboundMsg(thread, 4, fresh),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRead(thread, 3); err != nil {
		t.Fatal(err)
	}
	badge, _ := s.Unread()
	if badge.Total != 1 {
		t.Fatalf("pre-compaction unread = %d, want 1 (only seq 4)", badge.Total)
	}

	ran, err := s.CompactIfNeeded()
	if err != nil || !ran {
		t.Fatalf("CompactIfNeeded = (%v, %v), want compaction (expiry threshold)", ran, err)
	}
	inbox := s.Inbox(thread)
	if len(inbox) != 2 || inbox[0].Seq != 3 {
		t.Fatalf("survivors = %d records (first seq %d), want the 2 fresh ones", len(inbox), inbox[0].Seq)
	}
	threads, _ := s.Threads()
	if len(threads) != 1 || threads[0].ReadUpTo != 3 {
		t.Errorf("ReadUpTo = %d after compaction, want 3 preserved (never rewound)", threads[0].ReadUpTo)
	}
	badge, _ = s.Unread()
	if badge.Total != 1 {
		t.Errorf("post-compaction unread = %d, want 1 recomputed from survivors", badge.Total)
	}
}

// TestCompaction_TotalCapOldestThreadTrim exercises the total-cap rule:
// oldest-updated threads are trimmed first, and unsent outbox records are
// NEVER shed by any prune rule.
func TestCompaction_TotalCapOldestThreadTrim(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	oldThread := AdminThread("old-dev")
	newThread := AdminThread("new-dev")
	if _, err := s.Ingest([]Message{
		inboundMsg(oldThread, 1, now.Add(-2*time.Hour)),
		inboundMsg(oldThread, 2, now.Add(-2*time.Hour)),
	}); err != nil {
		t.Fatal(err)
	}
	// An unsent outbox record in the old thread must survive every trim. Its
	// At matches the thread's age so the thread stays the oldest-updated one.
	unsent := validChat()
	unsent.ThreadID = oldThread
	unsent.ClientUUID = "uuid-unsent-survivor"
	unsent.At = now.Add(-2 * time.Hour)
	if _, err := s.Enqueue(unsent); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ingest([]Message{
		inboundMsg(newThread, 1, now),
		inboundMsg(newThread, 2, now),
	}); err != nil {
		t.Fatal(err)
	}

	s.totalCapBytes = s.logBytes - 1 // force the total-cap threshold
	ran, err := s.CompactIfNeeded()
	if err != nil || !ran {
		t.Fatalf("CompactIfNeeded = (%v, %v), want compaction (total cap)", ran, err)
	}
	if got := s.Inbox(oldThread); len(got) != 1 || !got[0].Unsent() {
		t.Fatalf("old thread has %d records, want exactly the never-shed unsent one", len(got))
	}
	if got := s.Inbox(newThread); len(got) != 2 {
		t.Errorf("newest thread trimmed (%d records), want it kept", len(got))
	}
}

// TestAppend_NeverRewritesLog pins the hot-path invariant (VAL-MSG-014/017):
// a normal per-message append extends the log (prior bytes untouched, exactly
// one line added) and never triggers a compaction rewrite.
func TestAppend_NeverRewritesLog(t *testing.T) {
	storePath := setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enqueue(validChat()); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	compactionsBefore := s.Health().CompactionTotal

	next := validChat()
	next.ClientUUID = "uuid-second"
	if _, err := s.Enqueue(next); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(storePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(after, before) {
		t.Fatal("append rewrote existing log bytes (must be pure O(1) extension)")
	}
	added := after[len(before):]
	if n := strings.Count(string(added), "\n"); n != 1 {
		t.Errorf("append added %d lines, want exactly 1", n)
	}
	if got := s.Health().CompactionTotal; got != compactionsBefore {
		t.Errorf("append triggered compaction (%d -> %d), must never compact per message", compactionsBefore, got)
	}
}

func countLogLines(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(data), "\n")
}
