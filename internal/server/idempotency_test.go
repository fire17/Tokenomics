package server

import (
	"strconv"
	"testing"
)

// TestIdemCache_BoundedEviction proves the admin idempotency cache is bounded
// (P10/P16): inserting many more distinct keys than the cap never grows the map
// past cap, the oldest keys are evicted first, and the most-recent cap keys stay
// live so an in-window replay still returns the captured response.
func TestIdemCache_BoundedEviction(t *testing.T) {
	c := newIdemCache()
	c.cap = 8 // shrink for the test; production uses maxIdemEntries

	const total = 100
	for i := 0; i < total; i++ {
		c.put(strconv.Itoa(i), idemEntry{status: 200, body: []byte(strconv.Itoa(i))})
		if len(c.m) > c.cap {
			t.Fatalf("after %d inserts len(m)=%d exceeds cap %d (unbounded growth)", i+1, len(c.m), c.cap)
		}
		if len(c.order) != len(c.m) {
			t.Fatalf("order/map desync: order=%d map=%d", len(c.order), len(c.m))
		}
	}

	// The most-recent cap keys are still present (a live retry replays them).
	for i := total - c.cap; i < total; i++ {
		if _, ok := c.get(strconv.Itoa(i)); !ok {
			t.Fatalf("recent key %d evicted; the retry window must retain the newest cap keys", i)
		}
	}
	// Every older key was evicted (oldest-first).
	for i := 0; i < total-c.cap; i++ {
		if _, ok := c.get(strconv.Itoa(i)); ok {
			t.Fatalf("stale key %d survived; eviction must drop the oldest first", i)
		}
	}
}

// TestIdemCache_ReplayDoesNotReorder confirms a same-key re-put updates in place
// without duplicating the order entry (so len(order)==len(m) stays true and a
// heavily-replayed key is not counted repeatedly toward the cap).
func TestIdemCache_ReplayDoesNotReorder(t *testing.T) {
	c := newIdemCache()
	c.cap = 4
	for i := 0; i < 10; i++ {
		c.put("k", idemEntry{status: 200, body: []byte(strconv.Itoa(i))})
	}
	if len(c.m) != 1 || len(c.order) != 1 {
		t.Fatalf("repeated same-key put grew the cache: map=%d order=%d, want 1/1", len(c.m), len(c.order))
	}
}
