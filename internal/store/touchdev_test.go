package store

import (
	"context"
	"testing"
	"time"
)

// TouchDev bumps LastSeen (the fleet heartbeat, B6) and is a no-op for an
// unknown dev (must never fail the request path).
func TestTouchDev_UpdatesLastSeenAndTolerAtesUnknown(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	m, err := New()
	if err != nil {
		t.Fatal(err)
	}
	m.SetNow(func() time.Time { return base })

	if _, err := m.CreateDev(ctx, Dev{DevID: "dev-1", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	// Advance the clock, then touch: LastSeen must move off the enroll instant.
	m.SetNow(func() time.Time { return base.Add(3 * time.Hour) })
	if err := m.TouchDev(ctx, "dev-1"); err != nil {
		t.Fatalf("TouchDev: %v", err)
	}
	d, err := m.Dev(ctx, "dev-1")
	if err != nil {
		t.Fatal(err)
	}
	if !d.LastSeen.Equal(base.Add(3 * time.Hour)) {
		t.Fatalf("LastSeen = %v, want %v (heartbeat did not advance)", d.LastSeen, base.Add(3*time.Hour))
	}

	// Unknown dev is a no-op, not an error.
	if err := m.TouchDev(ctx, "dev-nope"); err != nil {
		t.Fatalf("TouchDev unknown = %v, want nil", err)
	}
}
