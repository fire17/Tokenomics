package audit

import (
	"testing"
	"time"
)

func mkEntry(seq int64, action, target string) Entry {
	return Entry{
		Seq:    seq,
		At:     time.Date(2026, 7, 3, 12, int(seq), 0, 0, time.UTC),
		Actor:  "admin-1",
		Role:   "Admin",
		Action: action,
		Target: target,
	}
}

// buildChain seals a run of entries into a valid chain.
func buildChain(t *testing.T, n int) []Entry {
	t.Helper()
	out := make([]Entry, 0, n)
	prev := GenesisHash
	for i := 1; i <= n; i++ {
		e := Seal(prev, mkEntry(int64(i), "config-rev-create", "cfg-baseline"))
		out = append(out, e)
		prev = e.EntryHash
	}
	return out
}

// VAL-AUDIT-001: an untampered chain verifies clean.
func TestVerifyChain_Clean(t *testing.T) {
	chain := buildChain(t, 5)
	if at, ok := VerifyChain(chain); !ok {
		t.Fatalf("clean chain reported broken at %d", at)
	}
	// Empty chain is also clean.
	if at, ok := VerifyChain(nil); !ok {
		t.Fatalf("empty chain reported broken at %d", at)
	}
	// The first entry chains from the genesis anchor.
	if chain[0].PrevHash != GenesisHash {
		t.Fatalf("first entry prev_hash = %q, want %q", chain[0].PrevHash, GenesisHash)
	}
}

// VAL-AUDIT-001: altering a past entry's detail breaks the chain at that entry.
func TestVerifyChain_DetailTamperDetected(t *testing.T) {
	chain := buildChain(t, 6)
	// Mutate entry index 2's identifying content (as if editing detail_json in the
	// DB) WITHOUT recomputing its stored hash — a real tamper.
	chain[2].Detail = map[string]string{"injected": "true"}
	at, ok := VerifyChain(chain)
	if ok {
		t.Fatal("tampered chain verified clean")
	}
	if at != 2 {
		t.Fatalf("break reported at %d, want 2", at)
	}
}

// VAL-AUDIT-001: deleting a past entry breaks the chain (the successor's PrevHash
// no longer matches its new predecessor).
func TestVerifyChain_DeletionDetected(t *testing.T) {
	chain := buildChain(t, 6)
	// Remove index 3.
	tampered := append(append([]Entry{}, chain[:3]...), chain[4:]...)
	at, ok := VerifyChain(tampered)
	if ok {
		t.Fatal("deletion left the chain verifying clean")
	}
	if at != 3 {
		t.Fatalf("break reported at %d, want 3 (the successor of the deleted row)", at)
	}
}

// VAL-AUDIT-001: reordering two entries breaks the chain.
func TestVerifyChain_ReorderDetected(t *testing.T) {
	chain := buildChain(t, 5)
	chain[1], chain[2] = chain[2], chain[1]
	if _, ok := VerifyChain(chain); ok {
		t.Fatal("reordered chain verified clean")
	}
}

// A silently re-hashed forgery (attacker recomputes entry_hash after editing) is
// STILL detected because prev_hash no longer matches the real predecessor's hash
// and every downstream hash diverges.
func TestVerifyChain_RehashForgeryDetected(t *testing.T) {
	chain := buildChain(t, 5)
	// Edit entry 2 AND recompute only its own entry_hash from its own (wrong)
	// prev_hash — but leave the real predecessor untouched.
	chain[2].Target = "cfg-evil"
	chain[2].EntryHash = ChainHash(chain[2].PrevHash, chain[2])
	at, ok := VerifyChain(chain)
	if ok {
		t.Fatal("a re-hashed forgery verified clean")
	}
	// The forged row itself passes its local hash, but entry 3's PrevHash now
	// mismatches the forged entry's new hash → break at 3.
	if at != 3 {
		t.Fatalf("break reported at %d, want 3", at)
	}
}
