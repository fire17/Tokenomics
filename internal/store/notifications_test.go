package store

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// VAL-NOTIF-007 (store leg): the per-admin feed is BOUNDED — a chatty emitter
// cannot grow it without limit. Emit far past MaxNotificationsPerAdmin and assert
// the feed caps at the bound, the NEWEST rows are retained (oldest evicted), and
// order is newest-first. Dedupe + read-state round-trip are covered by
// mission_entities_test.go; this pins the eviction contract the saturation
// evidence rests on.
func TestNotifications_BoundedSaturation(t *testing.T) {
	m := mustMem(t)
	m.SetNow(func() time.Time { return time.Unix(0, 0).UTC() })
	ctx := context.Background()

	const over = MaxNotificationsPerAdmin + 137
	for i := 0; i < over; i++ {
		if _, err := m.AddNotification(ctx, Notification{
			Sub:       "admin-1",
			Kind:      "rollout",
			Title:     "halt",
			DedupeKey: fmt.Sprintf("rollout-halted:ro-%d", i), // distinct → no dedupe
		}); err != nil {
			t.Fatalf("AddNotification %d: %v", i, err)
		}
	}

	// A second admin is untouched by the first's saturation (per-admin bound).
	if _, err := m.AddNotification(ctx, Notification{Sub: "admin-2", Kind: "approval", Title: "x", DedupeKey: "k"}); err != nil {
		t.Fatalf("admin-2 add: %v", err)
	}

	feed, err := m.Notifications(ctx, "admin-1")
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	if len(feed) != MaxNotificationsPerAdmin {
		t.Fatalf("feed len = %d, want capped at %d", len(feed), MaxNotificationsPerAdmin)
	}
	// Newest-first: row 0 is the LAST emitted (ro-(over-1)); the tail is the
	// oldest surviving row (ro-137, since ro-0..136 were evicted).
	wantNewest := fmt.Sprintf("rollout-halted:ro-%d", over-1)
	if feed[0].DedupeKey != wantNewest {
		t.Fatalf("newest row = %q, want %q", feed[0].DedupeKey, wantNewest)
	}
	wantOldest := fmt.Sprintf("rollout-halted:ro-%d", over-MaxNotificationsPerAdmin)
	if feed[len(feed)-1].DedupeKey != wantOldest {
		t.Fatalf("oldest surviving row = %q, want %q (older ones evicted)", feed[len(feed)-1].DedupeKey, wantOldest)
	}
	// The evicted rows are gone — none of ro-0..ro-(over-Max-1) survive.
	for _, n := range feed {
		var idx int
		fmt.Sscanf(n.DedupeKey, "rollout-halted:ro-%d", &idx)
		if idx < over-MaxNotificationsPerAdmin {
			t.Fatalf("evicted row survived: %q", n.DedupeKey)
		}
	}

	if a2, _ := m.Notifications(ctx, "admin-2"); len(a2) != 1 {
		t.Fatalf("admin-2 feed len = %d, want 1 (isolation)", len(a2))
	}
}

func mustMem(t *testing.T) *Memory {
	t.Helper()
	m, err := New()
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	return m
}
