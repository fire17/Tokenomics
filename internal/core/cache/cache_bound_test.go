package cache

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// VAL-CACHE-001: inserting more than the entry cap evicts the least-recently-
// touched entries so Len() stays <= cap, and a Lookup of an evicted key misses.
func TestCacheEntryCap(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	s := Open(p)
	s.maxEntries = 3
	s.maxBytes = 1 << 30 // isolate the ENTRY-COUNT cap from the byte cap

	const capN, k = 3, 3
	for i := 0; i < capN+k; i++ {
		s.Put(fmt.Sprintf("/f%d", i), 1, 1, json.RawMessage(`1`))
	}

	if s.Len() > capN {
		t.Fatalf("Len = %d, must be <= cap %d after %d inserts", s.Len(), capN, capN+k)
	}
	// The first K inserted are the least-recently-touched → evicted (miss).
	for i := 0; i < k; i++ {
		if _, hit := s.Lookup(fmt.Sprintf("/f%d", i), 1, 1); hit {
			t.Errorf("/f%d should have been evicted (least-recently-touched)", i)
		}
	}
	// The last `cap` inserted survive (hit).
	for i := k; i < capN+k; i++ {
		if _, hit := s.Lookup(fmt.Sprintf("/f%d", i), 1, 1); !hit {
			t.Errorf("/f%d should survive the entry cap", i)
		}
	}
}

// VAL-CACHE-001: eviction is by least-recently-TOUCHED, not least-recently-
// INSERTED — a Lookup that touches an older entry protects it from eviction.
func TestCacheEntryCap_TouchProtectsFromEviction(t *testing.T) {
	s := Open(filepath.Join(t.TempDir(), "c.json"))
	s.maxEntries = 2
	s.maxBytes = 1 << 30

	s.Put("/a", 1, 1, json.RawMessage(`1`))
	s.Put("/b", 1, 1, json.RawMessage(`1`)) // at cap: {a,b}
	// Touch /a so it becomes most-recently-used; /b is now the LRU.
	if _, hit := s.Lookup("/a", 1, 1); !hit {
		t.Fatal("/a must hit")
	}
	s.Put("/c", 1, 1, json.RawMessage(`1`)) // over cap → evict LRU = /b

	if _, hit := s.Lookup("/a", 1, 1); !hit {
		t.Error("/a was touched most recently; must survive eviction")
	}
	if _, hit := s.Lookup("/b", 1, 1); hit {
		t.Error("/b was least-recently-touched; must be evicted")
	}
	if _, hit := s.Lookup("/c", 1, 1); !hit {
		t.Error("/c was just inserted; must survive")
	}
	if s.Len() != 2 {
		t.Errorf("Len = %d, want 2", s.Len())
	}
}

// VAL-CACHE-002: when accumulated entry bytes would exceed the byte cap, Put
// evicts so the store's accounted total stays <= maxBytes, and Save() writes a
// file no larger than the cap.
func TestCacheByteCap(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	s := Open(p)
	s.maxEntries = 1_000_000 // isolate the BYTE cap from the entry-count cap
	s.maxBytes = 2048

	// Each value is ~200 bytes; accounted per entry ≈ key+value+overhead ≈ 270,
	// so ~40 inserts far exceed the 2 KiB byte cap and must force eviction.
	val := json.RawMessage(`"` + strings.Repeat("x", 200) + `"`)
	const n = 40
	for i := 0; i < n; i++ {
		s.Put(fmt.Sprintf("/file-%03d", i), int64(i), int64(i), val)
	}

	// Invariant: the accounted total (incl. the fixed document envelope) never
	// exceeds the cap.
	if docOverhead+s.curBytes > s.maxBytes {
		t.Fatalf("accounted total docOverhead(%d)+curBytes(%d) exceeds cap %d",
			docOverhead, s.curBytes, s.maxBytes)
	}
	// Eviction must actually have happened (we inserted far more than fits).
	if s.Len() >= n {
		t.Fatalf("no eviction under the byte cap: Len=%d after %d inserts", s.Len(), n)
	}
	if s.Len() == 0 {
		t.Fatal("byte cap evicted everything; a few small entries should fit")
	}
	// The most-recently inserted entry survives; the first is gone.
	last := fmt.Sprintf("/file-%03d", n-1)
	if _, hit := s.Lookup(last, int64(n-1), int64(n-1)); !hit {
		t.Errorf("%s (most recent) must survive the byte cap", last)
	}
	if _, hit := s.Lookup("/file-000", 0, 0); hit {
		t.Error("/file-000 (least recent) must be evicted by the byte cap")
	}

	// Save() must write a file no larger than the cap.
	if err := s.Save(); err != nil {
		t.Fatalf("Save: %v", err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Size() > s.maxBytes {
		t.Fatalf("saved cache file is %d bytes, exceeds byte cap %d", fi.Size(), s.maxBytes)
	}
}

// A single value larger than the whole byte budget is dropped rather than
// breaching the cap — the invariant holds unconditionally (degrades to "that
// file is re-parsed next run", never "cache file grows without bound").
func TestCacheByteCap_OversizedSingleEntryDropped(t *testing.T) {
	p := filepath.Join(t.TempDir(), "c.json")
	s := Open(p)
	s.maxEntries = 1_000_000
	s.maxBytes = 512

	huge := json.RawMessage(`"` + strings.Repeat("y", 4096) + `"`) // alone > cap
	s.Put("/huge", 1, 1, huge)

	if _, hit := s.Lookup("/huge", 1, 1); hit {
		t.Error("an entry larger than the whole byte budget must not be retained")
	}
	if docOverhead+s.curBytes > s.maxBytes {
		t.Fatalf("byte cap breached: docOverhead(%d)+curBytes(%d) > %d", docOverhead, s.curBytes, s.maxBytes)
	}
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Stat(p); err == nil && fi.Size() > s.maxBytes {
		t.Fatalf("saved file %d bytes exceeds cap %d", fi.Size(), s.maxBytes)
	}
}
