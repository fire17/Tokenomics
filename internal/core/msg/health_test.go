package msg

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestHealth_CountersAndGauges exercises every named metric of the P17 block
// (VAL-MSG-020): counters increment on their operations, gauges sample the
// live state, and msg_sync_age_s flows from LastSyncedAt (-1 before any sync).
func TestHealth_CountersAndGauges(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	if h := s.Health(); h.SyncAgeS != -1 {
		t.Errorf("msg_sync_age_s = %v before any sync, want -1", h.SyncAgeS)
	}

	// Two enqueues -> msg_enqueue_total 2, msg_queue_depth 2.
	for _, id := range []string{"uuid-h1", "uuid-h2"} {
		m := validChat()
		m.ClientUUID = id
		if _, err := s.Enqueue(m); err != nil {
			t.Fatal(err)
		}
	}
	// Ingest: 2 fresh + 1 uuid-duplicate + 1 unknown kind.
	now := time.Now().UTC()
	thread := AdminThread("dev1")
	m1 := inboundMsg(thread, 1, now)
	dup := inboundMsg(thread, 2, now)
	dup.ClientUUID = m1.ClientUUID // replay of the same client message
	unknown := inboundMsg(thread, 3, now)
	unknown.Kind = "future-kind"
	if applied, err := s.Ingest([]Message{m1, dup, unknown}); err != nil || applied != 2 {
		t.Fatalf("ingest: applied=%d err=%v, want 2 applied", applied, err)
	}

	h := s.Health()
	if h.EnqueueTotal != 2 {
		t.Errorf("msg_enqueue_total = %d, want 2", h.EnqueueTotal)
	}
	if h.IngestTotal != 2 {
		t.Errorf("msg_ingest_total = %d, want 2", h.IngestTotal)
	}
	if h.DedupeHitTotal != 1 {
		t.Errorf("msg_dedupe_hit_total = %d, want 1", h.DedupeHitTotal)
	}
	if h.UnknownKindTotal != 1 {
		t.Errorf("msg_unknown_kind_total = %d, want 1", h.UnknownKindTotal)
	}
	if h.CompactionTotal != 0 {
		t.Errorf("msg_compaction_total = %d, want 0", h.CompactionTotal)
	}
	if h.QueueDepth != 2 {
		t.Errorf("msg_queue_depth = %d, want 2 (outbox awaiting ack)", h.QueueDepth)
	}
	if h.UnreadTotal != 2 {
		t.Errorf("msg_unread_total = %d, want 2 (chat + unknown kind badge)", h.UnreadTotal)
	}
	if h.SyncAgeS < 0 || h.SyncAgeS > 60 {
		t.Errorf("msg_sync_age_s = %v, want a small non-negative age after ingest", h.SyncAgeS)
	}
}

// TestHealth_CountersPersistAcrossRuns pins the one-shot-CLI story: counters
// live in the index, so a fresh process reports cumulative totals.
func TestHealth_CountersPersistAcrossRuns(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ingest([]Message{inboundMsg(AdminThread("dev1"), 1, time.Now().UTC())}); err != nil {
		t.Fatal(err)
	}
	s2, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	if got := s2.Health().IngestTotal; got != 1 {
		t.Errorf("msg_ingest_total = %d after reopen, want the persisted 1", got)
	}
}

// TestHealth_NotComputedInTUIViewPath pins the off-the-hot-path clause of
// VAL-MSG-020: no internal/tui source samples the health block — Health() is
// invoked only by explicit callers (the headless CLI), never inside a
// View()/render path. The scan fails the moment a TUI file calls .Health(
// or touches the msg health/badge sampling.
func TestHealth_NotComputedInTUIViewPath(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate source tree")
	}
	tuiDir := filepath.Join(filepath.Dir(thisFile), "..", "..", "tui")
	entries, err := os.ReadDir(tuiDir)
	if err != nil {
		t.Fatalf("read internal/tui: %v", err)
	}
	checked := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(tuiDir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		checked++
		for _, forbidden := range []string{".Health(", "msg.Health"} {
			if strings.Contains(string(src), forbidden) {
				t.Errorf("internal/tui/%s references %q — health metrics must never be computed in the TUI View path (P17)", e.Name(), forbidden)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no TUI sources scanned (path wrong?)")
	}
}
