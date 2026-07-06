package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// schedHarness builds a minimal server over a fresh Memory store with a pinned
// clock so the periodic-deploy scheduler fires deterministically.
func schedHarness(t *testing.T, now time.Time) (*Server, *store.Memory) {
	t.Helper()
	mem, err := store.New()
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	mem.SetNow(func() time.Time { return now })
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Config{Store: mem, Logger: quiet, Now: func() time.Time { return now }})
	// Seed a device + a config rev so a periodic assignment can bind to real data.
	if _, err := mem.CreateDev(context.Background(), store.Dev{DevID: "dev-x", Name: "x", Status: "active"}); err != nil {
		t.Fatalf("create dev: %v", err)
	}
	return srv, mem
}

// TestScheduler_FiresDuePeriodicDeploy proves the server-side loop fires a
// periodic assignment whose next_deploy_at has arrived: it records a
// mode="periodic" deploy-history row + an audit entry and advances next_deploy_at
// (VAL-DEPLOY-008). The SPA runs no timer; this is the spine loop.
func TestScheduler_FiresDuePeriodicDeploy(t *testing.T) {
	now := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	srv, mem := schedHarness(t, now)
	ctx := context.Background()

	a, _ := mem.CreateAssignment(ctx, store.Assignment{
		Target: "dev:dev-x", ConfigID: "c", Rev: "r", State: "active",
		Deploy: store.DeploySpec{Mode: "periodic", Cadence: store.Cadence{Every: "1h"}},
	})
	// Due one minute ago.
	_ = mem.SetAssignmentNextDeploy(ctx, a.ID, now.Add(-time.Minute))

	fired := srv.runDuePeriodicDeploys(ctx, now)
	if fired != 1 {
		t.Fatalf("fired = %d, want 1", fired)
	}
	hist, _ := mem.DeployHistory(ctx)
	if len(hist) != 1 || hist[0].Mode != "periodic" || hist[0].Actor != "scheduler" {
		t.Fatalf("deploy history = %+v, want 1 periodic scheduler row", hist)
	}
	// next_deploy_at advanced into the future by the cadence.
	got, _ := mem.Assignment(ctx, a.ID)
	if got.NextDeployAt == nil || !got.NextDeployAt.After(now) {
		t.Fatalf("next_deploy_at not advanced: %+v", got.NextDeployAt)
	}
	// An audit entry was recorded for the off-HTTP periodic fire.
	entries, _ := mem.AuditEntries(ctx)
	if len(entries) == 0 || entries[len(entries)-1].Action != "deploy.periodic" {
		t.Fatalf("want a deploy.periodic audit entry, got %+v", entries)
	}

	// A second tick at the same instant does NOT double-fire (next_deploy_at moved).
	if again := srv.runDuePeriodicDeploys(ctx, now); again != 0 {
		t.Fatalf("second tick fired %d, want 0 (not yet due)", again)
	}
}

// TestScheduler_ManualNotFired proves a manual assignment is never fired by the
// scheduler — only an explicit POST /v1/deploy triggers it (VAL-DEPLOY-007/008).
func TestScheduler_ManualNotFired(t *testing.T) {
	now := time.Date(2026, 7, 4, 12, 0, 0, 0, time.UTC)
	srv, mem := schedHarness(t, now)
	ctx := context.Background()
	a, _ := mem.CreateAssignment(ctx, store.Assignment{
		Target: "dev:dev-x", ConfigID: "c", Rev: "r", State: "active",
		Deploy: store.DeploySpec{Mode: "manual"},
	})
	_ = mem.SetAssignmentNextDeploy(ctx, a.ID, now.Add(-time.Hour)) // even if stamped
	if fired := srv.runDuePeriodicDeploys(ctx, now); fired != 0 {
		t.Fatalf("manual assignment fired %d, want 0", fired)
	}
}

// TestScheduler_WindowDefers proves a due run is deferred while its quiet-hours
// window forbids a run, and fires once the window opens (VAL-DEPLOY-010).
func TestScheduler_WindowDefers(t *testing.T) {
	ctx := context.Background()
	// Sunday 03:00 UTC — outside a mon-fri 09:00-17:00 window.
	closed := time.Date(2026, 7, 5, 3, 0, 0, 0, time.UTC) // 2026-07-05 is a Sunday
	srv, mem := schedHarness(t, closed)
	win := &store.DeployWindow{Days: []string{"mon", "tue", "wed", "thu", "fri"}, Start: "09:00", End: "17:00", TZ: "UTC"}
	a, _ := mem.CreateAssignment(ctx, store.Assignment{
		Target: "dev:dev-x", ConfigID: "c", Rev: "r", State: "active",
		Deploy: store.DeploySpec{Mode: "periodic", Cadence: store.Cadence{Every: "1h"}},
		Window: win,
	})
	_ = mem.SetAssignmentNextDeploy(ctx, a.ID, closed.Add(-time.Minute))
	if fired := srv.runDuePeriodicDeploys(ctx, closed); fired != 0 {
		t.Fatalf("fired inside quiet hours = %d, want 0 (deferred)", fired)
	}
	// Monday 10:00 UTC — inside the window.
	open := time.Date(2026, 7, 6, 10, 0, 0, 0, time.UTC) // Monday
	mem.SetNow(func() time.Time { return open })
	if fired := srv.runDuePeriodicDeploys(ctx, open); fired != 1 {
		t.Fatalf("fired once window open = %d, want 1", fired)
	}
}

// TestWithinWindow covers the quiet-hours predicate incl. the midnight wrap.
func TestWithinWindow(t *testing.T) {
	mon10 := time.Date(2026, 7, 6, 10, 0, 0, 0, time.UTC) // Monday 10:00
	sat10 := time.Date(2026, 7, 4, 10, 0, 0, 0, time.UTC) // Saturday 10:00
	cases := []struct {
		name string
		win  store.DeployWindow
		t    time.Time
		want bool
	}{
		{"in-day-and-hours", store.DeployWindow{Days: []string{"mon"}, Start: "09:00", End: "17:00", TZ: "UTC"}, mon10, true},
		{"wrong-day", store.DeployWindow{Days: []string{"mon"}, Start: "09:00", End: "17:00", TZ: "UTC"}, sat10, false},
		{"before-hours", store.DeployWindow{Start: "12:00", End: "17:00", TZ: "UTC"}, mon10, false},
		{"empty-unconstrained", store.DeployWindow{}, sat10, true},
		{"midnight-wrap-in", store.DeployWindow{Start: "22:00", End: "06:00", TZ: "UTC"}, time.Date(2026, 7, 6, 23, 0, 0, 0, time.UTC), true},
		{"midnight-wrap-out", store.DeployWindow{Start: "22:00", End: "06:00", TZ: "UTC"}, mon10, false},
	}
	for _, c := range cases {
		if got := withinWindow(c.win, c.t); got != c.want {
			t.Errorf("%s: withinWindow = %v, want %v", c.name, got, c.want)
		}
	}
}
