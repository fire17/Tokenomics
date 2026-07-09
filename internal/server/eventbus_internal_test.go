package server

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"tokenomics/internal/wire"
)

// The unified event bus (eventbus.go) must satisfy four load-bearing guarantees
// (revamp B3): (1) a mutation publishes ONCE and both SSE + audit observe it;
// (2) rollout ring transitions reach the SSE stream; (3) the 1024 replay ring
// still holds; (4) a previously-double-writing path (inbox: fleet + nudge, freeze:
// fleet + broadcast) fans to BOTH audiences with NO spurious/duplicate audit row.

// countByName tallies buffered SSE frames of a given event name from a hub/nudge
// replay snapshot.
func countByName(evs []sseEvent, name string) int {
	n := 0
	for _, e := range evs {
		if e.name == name {
			n++
		}
	}
	return n
}

// TestBus_RolloutRingEnter_OneSSEOneAudit proves the core unification: entering a
// ring publishes ONE bus event that the SSE fleet stream AND the audit trail both
// observe — exactly one `rollout` SSE frame and exactly one `rollout.ring_enter`
// audit row, no duplicate from the old parallel hub.Publish + AppendAudit paths.
func TestBus_RolloutRingEnter_OneSSEOneAudit(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, _ := rolloutHarness(t, t0)
	ctx := context.Background()
	seedDev(t, mem, "c1", "canary")

	rings := []*RingState{{
		Name: "ring0", Selector: "team:canary", State: ringPending,
		Dwell: time.Minute, Timeout: 10 * time.Minute, Success: 1.0, Failure: 0.5,
	}}
	ro := newRollout("ro-1", "revA", "team:canary", rings, t0)
	srv.startScoped(ctx, ro, t0) // enters ring0 → one bus publish

	_, unsub, replay := srv.hub.subscribe(0)
	defer unsub()
	if got := countByName(replay, EventRollout); got != 1 {
		t.Fatalf("SSE rollout frames = %d, want exactly 1 (no double-publish)", got)
	}

	entries, err := mem.AuditEntries(ctx)
	if err != nil {
		t.Fatalf("audit read: %v", err)
	}
	nEnter := 0
	for _, e := range entries {
		if e.Action == "rollout.ring_enter" {
			nEnter++
			if e.Target != "team:canary" || e.Role != "system" || e.Actor != ro.CreatedBy {
				t.Fatalf("ring_enter audit dims = actor %q role %q target %q; want %q/system/team:canary",
					e.Actor, e.Role, e.Target, ro.CreatedBy)
			}
		}
	}
	if nEnter != 1 {
		t.Fatalf("rollout.ring_enter audit rows = %d, want exactly 1 (no double-audit)", nEnter)
	}
}

// TestBus_RolloutToComplete_TransitionsOnSSEAndAudit drives a single-ring rollout
// to completion and proves each ring transition fans to BOTH the SSE stream and
// the audit trail exactly once: audit holds exactly [ring_enter, complete] and the
// SSE stream carries a rail-100 (complete) frame.
func TestBus_RolloutToComplete_TransitionsOnSSEAndAudit(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, setNow := rolloutHarness(t, t0)
	ctx := context.Background()
	seedDev(t, mem, "c1", "canary")

	rings := []*RingState{{
		Name: "ring0", Selector: "team:canary", State: ringPending,
		Dwell: time.Minute, Timeout: 10 * time.Minute, Success: 1.0, Failure: 0.5,
	}}
	ro := newRollout("ro-2", "revA", "team:canary", rings, t0)
	srv.startScoped(ctx, ro, t0)

	// Device converges on the target rev, then dwell elapses → passRing → complete.
	t1 := t0.Add(30 * time.Second)
	seedReport(t, mem, "c1", "revA", t1, true, 0)
	t2 := t0.Add(2 * time.Minute)
	setNow(t2)
	srv.rolloutMu.Lock()
	srv.advanceRunning(ctx, ro, t2)
	srv.rolloutMu.Unlock()

	if ro.State != RolloutComplete {
		t.Fatalf("rollout state = %q, want complete", ro.State)
	}

	entries, err := mem.AuditEntries(ctx)
	if err != nil {
		t.Fatalf("audit read: %v", err)
	}
	var rolloutAudits []string
	for _, e := range entries {
		if len(e.Action) >= 8 && e.Action[:8] == "rollout." {
			rolloutAudits = append(rolloutAudits, e.Action)
		}
	}
	// Exactly the two terminal transitions, each once (no progress-rail audit).
	if len(rolloutAudits) != 2 || rolloutAudits[0] != "rollout.ring_enter" || rolloutAudits[1] != "rollout.complete" {
		t.Fatalf("rollout audit actions = %v, want [rollout.ring_enter rollout.complete]", rolloutAudits)
	}

	_, unsub, replay := srv.hub.subscribe(0)
	defer unsub()
	if countByName(replay, EventRollout) < 2 {
		t.Fatalf("SSE rollout frames = %d, want >=2 (enter + complete)", countByName(replay, EventRollout))
	}
	sawComplete := false
	for _, e := range replay {
		if e.name != EventRollout {
			continue
		}
		var m map[string]any
		if json.Unmarshal(e.data, &m) == nil {
			if pct, ok := m["pct"].(float64); ok && pct == 100 {
				sawComplete = true
			}
		}
	}
	if !sawComplete {
		t.Fatal("no rail-100 (complete) frame on the SSE stream")
	}
}

// TestBus_InboxFanout_NoAudit proves a previously-double-writing path: one inbox
// bus publish reaches BOTH the admin fleet SSE stream and the addressed dev's
// nudge stream, and writes ZERO audit rows (the message write is not an admin
// mutation — no audit is correct, and the bus adds none).
func TestBus_InboxFanout_NoAudit(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, _ := rolloutHarness(t, t0)
	ctx := context.Background()

	hint := wire.InboxEvent{Since: 4}
	srv.bus.publish(ctx, Event{
		Kind: EventInbox, Fleet: true, FleetName: EventInbox,
		Payload: hint, NudgeDevs: []string{"dev-a"}, NudgeName: wire.EventInbox,
	})

	_, unsubHub, hubReplay := srv.hub.subscribe(0)
	defer unsubHub()
	if got := countByName(hubReplay, EventInbox); got != 1 {
		t.Fatalf("fleet inbox frames = %d, want 1", got)
	}
	_, unsubN, nudgeReplay := srv.nudge.stream("dev-a").subscribe(0)
	defer unsubN()
	if got := countByName(nudgeReplay, wire.EventInbox); got != 1 {
		t.Fatalf("nudge inbox frames = %d, want 1", got)
	}
	entries, err := mem.AuditEntries(ctx)
	if err != nil {
		t.Fatalf("audit read: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("inbox produced %d audit rows, want 0 (no spurious/double audit)", len(entries))
	}
}

// TestBus_FreezeBroadcast_NoAudit proves the freeze path fans to the admin stream
// AND every open agent stream via one publish, with no audit row (the four-eyes
// co-sign that triggers it is audited by the mutation middleware, not here).
func TestBus_FreezeBroadcast_NoAudit(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, _ := rolloutHarness(t, t0)
	ctx := context.Background()

	// A broadcast only reaches KNOWN streams — register one first.
	stream := srv.nudge.stream("dev-b")

	srv.bus.publish(ctx, Event{
		Kind: EventFreeze, Fleet: true, FleetName: EventFreeze,
		Payload: freezePayload{ID: "freeze-1", Active: true, TTLS: 60}, NudgeBroadcast: true, NudgeName: EventFreeze,
	})

	_, unsubHub, hubReplay := srv.hub.subscribe(0)
	defer unsubHub()
	if got := countByName(hubReplay, EventFreeze); got != 1 {
		t.Fatalf("fleet freeze frames = %d, want 1", got)
	}
	_, unsubN, nudgeReplay := stream.subscribe(0)
	defer unsubN()
	if got := countByName(nudgeReplay, EventFreeze); got != 1 {
		t.Fatalf("broadcast freeze frames = %d, want 1", got)
	}
	entries, err := mem.AuditEntries(ctx)
	if err != nil {
		t.Fatalf("audit read: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("freeze produced %d audit rows, want 0", len(entries))
	}
}

// TestBus_ReplayRingIntegrity proves the 1024 SSE replay ring still holds through
// the bus: publishing beyond the cap bounds the buffer, and a Last-Event-ID
// subscribe replays gaplessly only the events strictly after the cursor.
func TestBus_ReplayRingIntegrity(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, _, _ := rolloutHarness(t, t0)

	const extra = 5
	var midID int64
	for i := 0; i < sseBufferSize+extra; i++ {
		id := srv.PublishFleetEvent(context.Background(), EventFleetTile, map[string]any{"n": i})
		if i == sseBufferSize/2 {
			midID = id
		}
	}

	_, unsub, replay := srv.hub.subscribe(0)
	defer unsub()
	if len(replay) != sseBufferSize {
		t.Fatalf("replay len = %d, want the ring cap %d", len(replay), sseBufferSize)
	}
	// Ids strictly increasing, contiguous within the retained window (no gaps/dups).
	for i := 1; i < len(replay); i++ {
		if replay[i].id != replay[i-1].id+1 {
			t.Fatalf("replay ids not contiguous at %d: %d then %d", i, replay[i-1].id, replay[i].id)
		}
	}

	_, unsub2, tail := srv.hub.subscribe(midID)
	defer unsub2()
	for _, e := range tail {
		if e.id <= midID {
			t.Fatalf("Last-Event-ID resume replayed id %d <= cursor %d (not gapless-after)", e.id, midID)
		}
	}
}

// TestBus_AuditSink_SingleWritePath proves an Audit-only Event writes exactly one
// row through the bus auditSink with the recorded actor/role/action/target, and
// does not touch the SSE or nudge backends.
func TestBus_AuditSink_SingleWritePath(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, _ := rolloutHarness(t, t0)
	ctx := context.Background()

	srv.bus.publish(ctx, Event{
		Kind: "POST /v1/configs", Actor: "admin@corp.test",
		Role: "Owner", Target: "/v1/configs", Detail: map[string]string{"request_id": "req-1"}, Audit: true,
	})

	entries, err := mem.AuditEntries(ctx)
	if err != nil {
		t.Fatalf("audit read: %v", err)
	}
	if len(entries) != 1 {
		t.Fatalf("audit rows = %d, want 1", len(entries))
	}
	e := entries[0]
	if e.Actor != "admin@corp.test" || e.Role != "Owner" || e.Action != "POST /v1/configs" || e.Target != "/v1/configs" {
		t.Fatalf("audit row = %+v, want the published dims", e)
	}
	// No SSE frame for an audit-only event.
	_, unsub, replay := srv.hub.subscribe(0)
	defer unsub()
	if len(replay) != 0 {
		t.Fatalf("audit-only event produced %d SSE frames, want 0", len(replay))
	}
}
