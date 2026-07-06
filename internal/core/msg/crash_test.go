package msg

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestCrash_InterruptedIndexWriteLoadsLastConsistentIndex simulates a crash
// mid-index-write (VAL-MSG-015): with temp-then-rename semantics
// (safeio.WriteConfigFileAtomic) an interrupted write leaves a stray temp
// file and the previous index intact — the store must load the last
// consistent index, never a partial one.
func TestCrash_InterruptedIndexWriteLoadsLastConsistentIndex(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	thread := AdminThread("dev1")
	if _, err := s.Ingest([]Message{
		inboundMsg(thread, 1, time.Now().UTC()),
		inboundMsg(thread, 2, time.Now().UTC()),
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRead(thread, 1); err != nil {
		t.Fatal(err) // persists the consistent index: ReadUpTo 1, Unread 1
	}

	// Crash simulation: the next index write dies mid-temp-file — a partial
	// temp sits beside the intact index, the rename never happened.
	indexPath := indexPathFor(t)
	tmp := filepath.Join(filepath.Dir(indexPath), "."+IndexName+".tmp-crashed")
	if err := os.WriteFile(tmp, []byte(`{"schema_version":"1","threads":{"admin:dev1":{"read_up`), 0o600); err != nil {
		t.Fatal(err)
	}

	s2, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("reopen after interrupted index write: %v", err)
	}
	threads, _ := s2.Threads()
	if len(threads) != 1 || threads[0].ReadUpTo != 1 || threads[0].Unread != 1 {
		t.Fatalf("loaded index not the last consistent one: %+v", threads)
	}
	badge, _ := s2.Unread()
	if badge.Degraded {
		t.Error("consistent index load must not be degraded")
	}
}

// TestCrash_CorruptIndexRebuildsFromLog is the defense layer behind the
// atomic write: even if the index file itself is corrupt (a failure mode the
// temp-rename normally prevents), the store still loads — the log is the
// record of truth — with conservative (degraded) unread counts.
func TestCrash_CorruptIndexRebuildsFromLog(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ingest([]Message{inboundMsg(AdminThread("dev1"), 1, time.Now().UTC())}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(indexPathFor(t), []byte(`{"schema_version":"1","threads":{TRUNC`), 0o600); err != nil {
		t.Fatal(err)
	}
	s2, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("reopen with corrupt index: %v", err)
	}
	if got := s2.Inbox(AdminThread("dev1")); len(got) != 1 {
		t.Fatalf("log records lost on index rebuild: %d", len(got))
	}
	badge, _ := s2.Unread()
	if !badge.Degraded {
		t.Error("rebuilt index must surface Degraded (read cursors lost)")
	}
}

// TestCrash_PartialTrailingLineSkippedWithoutLoss pins the log half of
// VAL-MSG-015: a crash-truncated trailing NDJSON line is skipped on load
// without losing prior records, and a subsequent append starts a fresh line
// (never gluing onto the partial one).
func TestCrash_PartialTrailingLineSkippedWithoutLoss(t *testing.T) {
	storePath := setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Ingest([]Message{
		inboundMsg(AdminThread("dev1"), 1, time.Now().UTC()),
		inboundMsg(AdminThread("dev1"), 2, time.Now().UTC()),
	}); err != nil {
		t.Fatal(err)
	}

	// Crash simulation: a write died mid-line — truncated JSON, no newline.
	f, err := os.OpenFile(storePath, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(`{"schema_version":"1","seq":3,"thread_id":"admin:dev1","fr`); err != nil {
		t.Fatal(err)
	}
	f.Close()

	s2, err := OpenStore(StoreName)
	if err != nil {
		t.Fatalf("reopen with partial trailing line: %v", err)
	}
	if got := s2.Inbox(AdminThread("dev1")); len(got) != 2 {
		t.Fatalf("prior records lost around the partial line: got %d, want 2", len(got))
	}

	// The next append must land as its own valid line.
	m := validChat()
	m.ClientUUID = "uuid-after-crash"
	if _, err := s2.Enqueue(m); err != nil {
		t.Fatal(err)
	}
	s3, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, got := range s3.Inbox(AdminThread("dev1")) {
		if got.ClientUUID == "uuid-after-crash" {
			found = true
		}
	}
	if !found {
		t.Fatal("post-crash append was corrupted by the partial trailing line")
	}
}

// TestCrash_IndexWriteIsTempThenRename proves the index writer really is
// safeio.WriteConfigFileAtomic-style temp-then-rename: after a persisting
// operation the directory holds no lingering temp files and the index is
// complete valid JSON.
func TestCrash_IndexWriteIsTempThenRename(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	thread := AdminThread("dev1")
	if _, err := s.Ingest([]Message{inboundMsg(thread, 1, time.Now().UTC())}); err != nil {
		t.Fatal(err)
	}
	if err := s.MarkRead(thread, 1); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(filepath.Dir(indexPathFor(t)))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != StoreName && e.Name() != IndexName {
			t.Errorf("unexpected file %q beside the store (temp not cleaned?)", e.Name())
		}
	}
	data, err := os.ReadFile(indexPathFor(t))
	if err != nil {
		t.Fatal(err)
	}
	var idx Index
	if err := json.Unmarshal(data, &idx); err != nil {
		t.Fatalf("persisted index is not complete valid JSON: %v", err)
	}
	if idx.Threads[thread].ReadUpTo != 1 {
		t.Errorf("persisted ReadUpTo = %d, want 1", idx.Threads[thread].ReadUpTo)
	}
}
