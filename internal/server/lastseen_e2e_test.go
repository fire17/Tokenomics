package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// VAL-LASTSEEN-001 (end-to-end half): ANY authenticated agent call refreshes the
// device's LastSeen via requireAgent — the fleet heartbeat is request-driven, not
// report-driven. The store seam alone is pinned by TestTouchDev_*; this drives the
// real HTTP path so the wiring in requireAgent can never silently vanish again
// (it was missing between 089d9aa and this test's introduction).
//
// Dossier: revamp-A2-agent-loop.md B6 — LastSeen was frozen at the enroll-time
// default (store/enroll.go:62-63, CreateDev's LastSeen=now), so stale devices
// were undetectable; the assertion below proves the heartbeat moves it past that.
func TestRequireAgent_TouchesLastSeen(t *testing.T) {
	ctx := context.Background()
	base := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	mem, err := store.New()
	if err != nil {
		t.Fatal(err)
	}
	mem.SetNow(func() time.Time { return base })
	if _, err := mem.CreateDev(ctx, store.Dev{DevID: "dev-hb", Status: "active"}); err != nil {
		t.Fatal(err)
	}

	srv := New(Config{
		Store:   mem,
		AgentID: HeaderAgentID, // documented mTLS stand-in: same requireAgent path
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	ts := httptest.NewUnstartedServer(srv)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)

	// Advance the clock past enrollment, then make one authed agent request.
	mem.SetNow(func() time.Time { return base.Add(2 * time.Hour) })
	req, err := http.NewRequest(http.MethodGet, ts.URL+"/v1/desired", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Dev-ID", "dev-hb")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatalf("agent request unexpectedly unauthenticated (status %d)", resp.StatusCode)
	}

	d, err := mem.Dev(ctx, "dev-hb")
	if err != nil {
		t.Fatal(err)
	}
	if !d.LastSeen.Equal(base.Add(2 * time.Hour)) {
		t.Fatalf("LastSeen = %v, want %v — requireAgent did not touch the heartbeat", d.LastSeen, base.Add(2*time.Hour))
	}
}
