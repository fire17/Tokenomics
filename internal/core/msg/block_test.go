package msg

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// W-MSG-QUEUE block filter-at-ingest evidence (VAL-BLOCK-001..003): the
// RES-FRIEND local complement to spine's server-side block-drop-at-ingress —
// a blocked peer never increments the local Badge, yet the record is stored
// (log+ack), and core/msg stays identity/relation-free.

// VAL-BLOCK-001: an injected BlockFilter returning true for peer P causes
// Ingest to not advance Unread/Badge for P's message — Badge.Total and the
// thread's Unread are both unchanged.
func TestBlock_FilteredPeerNeverIncrementsBadge(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	// Baseline: an unblocked peer's message counts.
	thread := PeerThread("me", "friend")
	if _, err := s.Ingest([]Message{inboundMsg(thread, 1, now)}); err != nil {
		t.Fatal(err)
	}
	before, _ := s.Unread()
	if before.Total != 1 {
		t.Fatalf("baseline badge = %d, want 1", before.Total)
	}

	// Block peer P: its inbound is dropped from the badge at ingest.
	s.SetBlockFilter(func(m Message) bool { return m.From == "blocked-peer" })
	blockedThread := PeerThread("me", "blocked-peer")
	bm := inboundMsg(blockedThread, 1, now)
	bm.From = "blocked-peer"
	applied, err := s.Ingest([]Message{bm})
	if err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Fatalf("applied = %d, want 1 (stored, only badge-suppressed)", applied)
	}

	after, _ := s.Unread()
	if after.Total != before.Total {
		t.Errorf("Badge.Total = %d after blocked ingest, want unchanged %d (VAL-BLOCK-001)", after.Total, before.Total)
	}
	if got := after.PerThread[blockedThread]; got != 0 {
		t.Errorf("blocked thread Unread = %d, want 0", got)
	}
	if h := s.Health(); h.BlockFilteredTotal != 1 {
		t.Errorf("msg_block_filtered_total = %d, want 1", h.BlockFilteredTotal)
	}

	// The unblocked peer still counts with the filter installed.
	if _, err := s.Ingest([]Message{inboundMsg(thread, 2, now)}); err != nil {
		t.Fatal(err)
	}
	final, _ := s.Unread()
	if final.Total != before.Total+1 {
		t.Errorf("unblocked ingest under an active filter: badge = %d, want %d", final.Total, before.Total+1)
	}
}

// VAL-BLOCK-002: a block-filtered message is still STORED — present in the
// thread log/Inbox (log+ack discipline, audit/forward-compat) while Unread
// stays 0. Storage and counting are decoupled.
func TestBlock_FilteredMessageStillStored(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	s.SetBlockFilter(func(m Message) bool { return m.From == "blocked-peer" })

	thread := PeerThread("me", "blocked-peer")
	bm := inboundMsg(thread, 1, time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC))
	bm.From = "blocked-peer"
	if _, err := s.Ingest([]Message{bm}); err != nil {
		t.Fatal(err)
	}

	// Present in the in-memory Inbox…
	got := s.Inbox(thread)
	if len(got) != 1 || got[0].ClientUUID != bm.ClientUUID {
		t.Fatalf("blocked message missing from Inbox: %d records", len(got))
	}
	// …and persisted in the NDJSON log on disk.
	logPath := filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "tokenomics", StoreName)
	raw, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), bm.ClientUUID) {
		t.Error("blocked message not persisted to the log (VAL-BLOCK-002 requires stored + suppressed)")
	}
	// …while the badge never moved.
	b, _ := s.Unread()
	if b.Total != 0 {
		t.Errorf("Unread total = %d, want 0", b.Total)
	}
	if meta, ok := s.idx.Threads[thread]; ok && meta.Unread != 0 {
		t.Errorf("thread Unread = %d, want 0", meta.Unread)
	}
}

// VAL-BLOCK-003 (behavior half): absent an injected filter the default is
// allow-all — every inbound counts.
func TestBlock_DefaultAllowAll(t *testing.T) {
	setupStoreEnv(t)
	s, err := OpenStore(StoreName)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 3, 12, 0, 0, 0, time.UTC)
	if _, err := s.Ingest([]Message{
		inboundMsg(PeerThread("a", "b"), 1, now),
		inboundMsg(AdminThread("a"), 1, now),
	}); err != nil {
		t.Fatal(err)
	}
	b, _ := s.Unread()
	if b.Total != 2 {
		t.Errorf("default (nil) filter badge = %d, want 2 (allow-all)", b.Total)
	}
	if h := s.Health(); h.BlockFilteredTotal != 0 {
		t.Errorf("msg_block_filtered_total = %d, want 0 with no filter", h.BlockFilteredTotal)
	}
}

// VAL-BLOCK-003 (arch half): core/msg defines no block/relation/identity
// state — the block knowledge lives entirely in the injected predicate. The
// import side (no social/identity package) is pinned by
// TestImportGraph_StdlibSafeioRegistryOnly; this check pins the state side:
// no non-test source declares a block/friend relation container, and the only
// block-related declarations are the BlockFilter func type, its setter, its
// store field, and its counter.
func TestBlock_CoreMsgHoldsNoRelationState(t *testing.T) {
	_, thisFile, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate source tree")
	}
	dir := filepath.Dir(thisFile)
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		// Strip line comments so prose (e.g. "relation-free") never trips the
		// scan; only CODE may not declare relation state.
		var code strings.Builder
		for _, line := range strings.Split(string(src), "\n") {
			if i := strings.Index(line, "//"); i >= 0 {
				line = line[:i]
			}
			code.WriteString(line)
			code.WriteString("\n")
		}
		lower := strings.ToLower(code.String())
		// A relation store would need a peer-keyed container or a state
		// machine: any such identifier is a violation. The allowed block
		// declarations are purely functional — the BlockFilter predicate
		// type, the store field of that type, SetBlockFilter, and the
		// BlockFilteredTotal counter.
		for _, decl := range []string{"blocklist", "blockedpeers", "blockset", "blocks[", "friendstate", "friendedge", "friendtransition", "relationstate"} {
			if strings.Contains(lower, decl) {
				t.Errorf("%s code contains %q — core/msg must hold no block/relation state (VAL-BLOCK-003)", name, decl)
			}
		}
	}
}
