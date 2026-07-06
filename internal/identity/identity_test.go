package identity

import (
	"context"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// seedStore builds a Memory store with one enrolled device whose last_seen is at
// `seen`, and returns it plus the fixed clock.
func seedStore(t *testing.T, seen time.Time) (*store.Memory, time.Time) {
	t.Helper()
	m, err := store.New()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	m.SetNow(func() time.Time { return now })
	if _, err := m.CreateDev(context.Background(), store.Dev{DevID: "dev-42", Name: "workstation-42", LastSeen: seen}); err != nil {
		t.Fatal(err)
	}
	return m, now
}

func TestResolveAndAdminThread(t *testing.T) {
	m, now := seedStore(t, now8m())
	p := New(Options{SelfID: "dev-42", Devs: m, Now: func() time.Time { return now }})

	if p.SelfID() != "dev-42" || p.DevID() != "dev-42" {
		t.Fatalf("SelfID/DevID = %q/%q, want dev-42", p.SelfID(), p.DevID())
	}
	if p.DevID() != p.SelfID() {
		t.Fatal("DevID() must equal SelfID()")
	}
	if got := p.OrgAdminThread(); got != "admin:dev-42" {
		t.Fatalf("OrgAdminThread = %q, want admin:dev-42", got)
	}
	h, err := p.Resolve(context.Background(), "dev-42")
	if err != nil {
		t.Fatal(err)
	}
	if h.DevID != "dev-42" || h.Name != "workstation-42" {
		t.Fatalf("Resolve = %+v, want {dev-42 workstation-42}", h)
	}
	if _, err := p.Resolve(context.Background(), "dev-nope"); err == nil {
		t.Fatal("Resolve of unknown dev returned no error")
	}
}

func TestPresenceOfflineWhenStaleOrNoStream(t *testing.T) {
	now := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)

	// Fresh last_seen + live stream → online.
	m, _ := seedStore(t, now.Add(-10*time.Second))
	live := New(Options{
		SelfID: "dev-42", Devs: m, Now: func() time.Time { return now },
		Live: LiveFunc(func(string) bool { return true }),
	})
	if pr := live.Presence(context.Background(), "dev-42"); !pr.Online {
		t.Fatal("want online with fresh last_seen + live stream")
	}

	// Fresh last_seen but hub reports NO live stream → offline.
	noStream := New(Options{
		SelfID: "dev-42", Devs: m, Now: func() time.Time { return now },
		Live: LiveFunc(func(string) bool { return false }),
	})
	if pr := noStream.Presence(context.Background(), "dev-42"); pr.Online {
		t.Fatal("want offline when SSE hub reports no live stream")
	}

	// Live stream but STALE last_seen → offline.
	stale, _ := seedStore(t, now.Add(-10*time.Minute))
	staleP := New(Options{
		SelfID: "dev-42", Devs: stale, Now: func() time.Time { return now },
		Live: LiveFunc(func(string) bool { return true }),
	})
	if pr := staleP.Presence(context.Background(), "dev-42"); pr.Online {
		t.Fatal("want offline when last_seen is stale")
	}

	// Unknown device → offline, no panic/error.
	if pr := live.Presence(context.Background(), "dev-unknown"); pr.Online {
		t.Fatal("unknown device must be offline")
	}
}

func now8m() time.Time {
	return time.Date(2026, 7, 2, 11, 59, 30, 0, time.UTC) // within default 90s window of 12:00
}
