package server

import (
	"context"
	"io"
	"log/slog"
	"testing"
	"time"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/store"
)

// rolloutHarness builds a server over a fresh Memory store with a MUTABLE pinned
// clock (returned setter) so the engine advances deterministically — no sleeps.
func rolloutHarness(t *testing.T, start time.Time) (*Server, *store.Memory, func(time.Time)) {
	t.Helper()
	mem, err := store.New()
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	clock := start
	getNow := func() time.Time { return clock }
	mem.SetNow(getNow)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Config{Store: mem, Logger: quiet, Now: getNow})
	set := func(tt time.Time) { clock = tt }
	return srv, mem, set
}

// seedDev creates a device optionally bound to a team.
func seedDev(t *testing.T, mem *store.Memory, id, team string) {
	t.Helper()
	if _, err := mem.CreateDev(context.Background(), store.Dev{DevID: id, TeamID: team, Status: "active"}); err != nil {
		t.Fatalf("create dev %s: %v", id, err)
	}
}

// seedReport upserts a report marking a device on rev at receivedAt. violations>0
// marks the applied attempt as failed; converged=false on the target rev also
// fails.
func seedReport(t *testing.T, mem *store.Memory, devID, rev string, receivedAt time.Time, converged bool, violations int) {
	t.Helper()
	var rec *policy.ReconcileBrief
	if !converged || violations > 0 {
		rec = &policy.ReconcileBrief{AppliedRev: rev, Converged: converged}
		if violations > 0 {
			rec.Violations = make([]policy.Violation, violations)
		}
	} else {
		rec = &policy.ReconcileBrief{AppliedRev: rev, Converged: true}
	}
	rep := store.Report{
		DevID:       devID,
		Rev:         rev,
		GeneratedAt: receivedAt,
		ReceivedAt:  receivedAt,
		Reconcile:   rec,
	}
	if _, err := mem.UpsertReport(context.Background(), rep); err != nil {
		t.Fatalf("upsert report %s: %v", devID, err)
	}
}

// startScoped stores + starts a scoped rollout the way handleCreateRollout does.
func (s *Server) startScoped(ctx context.Context, ro *RolloutStatus, now time.Time) {
	s.storeRollout(ro)
	s.rolloutMu.Lock()
	s.startRollout(ctx, ro, now)
	s.rolloutMu.Unlock()
}

func newRollout(id, rev, target string, rings []*RingState, now time.Time) *RolloutStatus {
	return &RolloutStatus{
		ID: id, ConfigID: "cfg", Rev: rev, Target: target, Rings: rings,
		CreatedBy: "admin@corp.test", CreatedAt: now, UpdatedAt: now,
	}
}

// TestRollout_HappyPath_TwoRings drives a canary→fleet progression: ring0
// (team:canary) applies and advances after dwell, ring1 ("*") applies and the
// rollout completes. It proves ring-by-ring DeployRecord rows + terminal state.
func TestRollout_HappyPath_TwoRings(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, setNow := rolloutHarness(t, t0)
	ctx := context.Background()

	seedDev(t, mem, "c1", "canary")
	seedDev(t, mem, "f1", "eng")
	seedDev(t, mem, "f2", "eng")

	rings := []*RingState{
		{Name: "canary", Selector: "team:canary", State: ringPending, Dwell: time.Minute, Timeout: time.Hour, Success: 1.0, Failure: 0.5},
		{Name: "fleet", Selector: "*", State: ringPending, Dwell: time.Minute, Timeout: time.Hour, Success: 1.0, Failure: 0.5},
	}
	ro := newRollout("ro-happy", "rev2", "*", rings, t0)
	srv.startScoped(ctx, ro, t0)

	if ro.State != RolloutRunning || ro.CurrentRing != 0 {
		t.Fatalf("after start: state=%s ring=%d, want running/0", ro.State, ro.CurrentRing)
	}
	if got := ro.Rings[0].Members; len(got) != 1 || got[0] != "c1" {
		t.Fatalf("ring0 members = %v, want [c1]", got)
	}
	if got := ro.Rings[1].Members; len(got) != 3 {
		t.Fatalf("ring1 members = %v, want 3 (whole fleet)", got)
	}

	// canary reports applied; dwell not yet elapsed → stays in ring0.
	seedReport(t, mem, "c1", "rev2", t0, true, 0)
	srv.evaluateRollouts(ctx, t0.Add(30*time.Second))
	if ro.CurrentRing != 0 || ro.Rings[0].State != ringActive {
		t.Fatalf("pre-dwell: ring=%d state=%s, want still ring0 active", ro.CurrentRing, ro.Rings[0].State)
	}

	// Dwell elapsed with success → advance to ring1.
	t1 := t0.Add(2 * time.Minute)
	setNow(t1)
	srv.evaluateRollouts(ctx, t1)
	if ro.CurrentRing != 1 || ro.Rings[0].State != ringPassed || ro.Rings[1].State != ringActive {
		t.Fatalf("post-dwell: ring=%d r0=%s r1=%s, want ring1 active", ro.CurrentRing, ro.Rings[0].State, ro.Rings[1].State)
	}

	// Whole fleet reports applied; dwell elapses → complete.
	for _, d := range []string{"c1", "f1", "f2"} {
		seedReport(t, mem, d, "rev2", t1, true, 0)
	}
	t2 := t1.Add(2 * time.Minute)
	setNow(t2)
	srv.evaluateRollouts(ctx, t2)
	if ro.State != RolloutComplete {
		t.Fatalf("final state = %s, want complete", ro.State)
	}

	// Two ring-enter DeployRecord rows, both Mode="rollout" with the ring name.
	hist, _ := mem.DeployHistory(ctx)
	rolloutRows := 0
	for _, h := range hist {
		if h.Mode == "rollout" {
			rolloutRows++
			if h.Ring == "" {
				t.Fatalf("rollout row missing ring tag: %+v", h)
			}
		}
	}
	if rolloutRows != 2 {
		t.Fatalf("rollout deploy rows = %d, want 2 (one per ring)", rolloutRows)
	}
}

// TestRollout_FailureThresholdRollsBack proves a ring that breaches its failure
// threshold auto-rolls-back the whole rollout — the blast radius never widens.
func TestRollout_FailureThresholdRollsBack(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, _ := rolloutHarness(t, t0)
	ctx := context.Background()
	seedDev(t, mem, "a", "t")
	seedDev(t, mem, "b", "t")

	rings := []*RingState{
		{Name: "ring0", Selector: "team:t", State: ringPending, Dwell: time.Minute, Timeout: time.Hour, Success: 1.0, Failure: 0.5},
	}
	ro := newRollout("ro-fail", "rev2", "team:t", rings, t0)
	srv.startScoped(ctx, ro, t0)

	// Both members report violations → failedFrac 1.0 ≥ 0.5 → rollback.
	seedReport(t, mem, "a", "rev2", t0, false, 1)
	seedReport(t, mem, "b", "rev2", t0, false, 2)
	srv.evaluateRollouts(ctx, t0.Add(10*time.Second))

	if ro.State != RolloutRolledBack {
		t.Fatalf("state = %s, want rolled_back", ro.State)
	}
	if ro.Reason == "" {
		t.Fatalf("rollback reason empty")
	}
	if ro.Rings[0].State != ringFailed {
		t.Fatalf("ring state = %s, want failed", ro.Rings[0].State)
	}
	hist, _ := mem.DeployHistory(ctx)
	sawRollback := false
	for _, h := range hist {
		if h.Mode == "rollback" {
			sawRollback = true
		}
	}
	if !sawRollback {
		t.Fatalf("no rollback deploy row recorded: %+v", hist)
	}
}

// TestRollout_TimeoutRollsBack proves a ring that never reaches success rolls
// back once its timeout elapses (rather than widening blindly).
func TestRollout_TimeoutRollsBack(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, setNow := rolloutHarness(t, t0)
	ctx := context.Background()
	seedDev(t, mem, "a", "t")
	rings := []*RingState{
		{Name: "ring0", Selector: "team:t", State: ringPending, Dwell: time.Minute, Timeout: 10 * time.Minute, Success: 1.0, Failure: 0.9},
	}
	ro := newRollout("ro-timeout", "rev2", "team:t", rings, t0)
	srv.startScoped(ctx, ro, t0)

	// No report arrives — appliedFrac stays 0. Before timeout: still running.
	setNow(t0.Add(5 * time.Minute))
	srv.evaluateRollouts(ctx, t0.Add(5*time.Minute))
	if ro.State != RolloutRunning {
		t.Fatalf("pre-timeout state = %s, want running", ro.State)
	}
	// After timeout: rollback.
	setNow(t0.Add(11 * time.Minute))
	srv.evaluateRollouts(ctx, t0.Add(11*time.Minute))
	if ro.State != RolloutRolledBack {
		t.Fatalf("post-timeout state = %s, want rolled_back", ro.State)
	}
}

// TestRollout_FourEyesGate proves a fleet-wide ("*") rollout stays PENDING and
// does not enter ring0 until its approval is co-signed by a DISTINCT approver —
// the engine never bypasses four-eyes (VAL-RBAC-003).
func TestRollout_FourEyesGate(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, _ := rolloutHarness(t, t0)
	ctx := context.Background()
	seedDev(t, mem, "a", "t")

	appr, _ := mem.CreateApproval(ctx, store.Approval{Kind: store.OpDeploy, Target: "*", ApprovedBy: "init@corp.test"})
	rings := []*RingState{{Name: "ring0", Selector: "*", State: ringPending, Dwell: time.Minute, Timeout: time.Hour, Success: 1.0, Failure: 0.5}}
	ro := newRollout("ro-4eyes", "rev2", "*", rings, t0)
	ro.State = RolloutPending
	ro.ApprovalID = appr.ID
	srv.storeRollout(ro)

	// Tick before approval → still pending, no ring entered.
	srv.evaluateRollouts(ctx, t0)
	if ro.State != RolloutPending {
		t.Fatalf("state = %s, want still pending before co-sign", ro.State)
	}
	if ro.Rings[0].State != ringPending {
		t.Fatalf("ring entered before approval: %s", ro.Rings[0].State)
	}

	// Self-approval is refused by the store (four-eyes distinctness).
	if _, err := mem.ResolveApproval(ctx, appr.ID, "init@corp.test", "approve"); err == nil {
		t.Fatalf("self-approval unexpectedly allowed")
	}
	// A distinct approver co-signs → next tick starts ring0.
	if _, err := mem.ResolveApproval(ctx, appr.ID, "cosign@corp.test", "approve"); err != nil {
		t.Fatalf("distinct co-sign failed: %v", err)
	}
	srv.evaluateRollouts(ctx, t0)
	if ro.State != RolloutRunning || ro.Rings[0].State != ringActive {
		t.Fatalf("after co-sign: state=%s ring=%s, want running/active", ro.State, ro.Rings[0].State)
	}
}

// TestRollout_FourEyesRejectAborts proves a rejected approval aborts the pending
// rollout rather than leaving it stuck.
func TestRollout_FourEyesRejectAborts(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, _ := rolloutHarness(t, t0)
	ctx := context.Background()
	appr, _ := mem.CreateApproval(ctx, store.Approval{Kind: store.OpDeploy, Target: "*", ApprovedBy: "init@corp.test"})
	ro := newRollout("ro-reject", "rev2", "*",
		[]*RingState{{Name: "ring0", Selector: "*", State: ringPending, Success: 1.0, Failure: 0.5}}, t0)
	ro.State = RolloutPending
	ro.ApprovalID = appr.ID
	srv.storeRollout(ro)

	if _, err := mem.ResolveApproval(ctx, appr.ID, "cosign@corp.test", "reject"); err != nil {
		t.Fatalf("reject failed: %v", err)
	}
	srv.evaluateRollouts(ctx, t0)
	if ro.State != RolloutRolledBack {
		t.Fatalf("state = %s, want rolled_back after reject", ro.State)
	}
}

// TestResolveMembers covers the three selector shapes.
func TestResolveMembers(t *testing.T) {
	t0 := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv, mem, _ := rolloutHarness(t, t0)
	ctx := context.Background()
	seedDev(t, mem, "a", "red")
	seedDev(t, mem, "b", "red")
	seedDev(t, mem, "c", "blue")

	if got := srv.resolveMembers(ctx, "*"); len(got) != 3 {
		t.Fatalf(`"*" members = %v, want 3`, got)
	}
	if got := srv.resolveMembers(ctx, "team:red"); len(got) != 2 || got[0] != "a" || got[1] != "b" {
		t.Fatalf(`team:red members = %v, want [a b]`, got)
	}
	if got := srv.resolveMembers(ctx, "dev:c"); len(got) != 1 || got[0] != "c" {
		t.Fatalf(`dev:c members = %v, want [c]`, got)
	}
}

// TestClassifyReport covers the applied/failed/pending judgement incl. the
// pre-entry staleness guard.
func TestClassifyReport(t *testing.T) {
	entry := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	after := entry.Add(time.Minute)
	before := entry.Add(-time.Minute)
	cases := []struct {
		name string
		rep  store.Report
		want string
	}{
		{"applied-converged", store.Report{Rev: "r2", ReceivedAt: after, Reconcile: &policy.ReconcileBrief{Converged: true}}, "applied"},
		{"applied-no-reconcile", store.Report{Rev: "r2", ReceivedAt: after}, "applied"},
		{"failed-violations", store.Report{Rev: "r2", ReceivedAt: after, Reconcile: &policy.ReconcileBrief{Violations: []policy.Violation{{}}}}, "failed"},
		{"failed-not-converged", store.Report{Rev: "r2", ReceivedAt: after, Reconcile: &policy.ReconcileBrief{Converged: false}}, "failed"},
		{"pending-old-rev", store.Report{Rev: "r1", ReceivedAt: after}, "pending"},
		{"pending-stale-pre-entry", store.Report{Rev: "r2", ReceivedAt: before, Reconcile: &policy.ReconcileBrief{Converged: true}}, "pending"},
	}
	for _, c := range cases {
		if got := classifyReport(c.rep, "r2", entry); got != c.want {
			t.Errorf("%s: classifyReport = %q, want %q", c.name, got, c.want)
		}
	}
}

// TestRolloutPct covers the fleet-coverage math incl. the empty-membership path.
func TestRolloutPct(t *testing.T) {
	half := &RolloutStatus{Rings: []*RingState{
		{Members: []string{"a", "b"}, Applied: []string{"a"}},
		{Members: []string{"c", "d"}, Applied: []string{"c"}},
	}}
	if got := rolloutPct(half); got != 50 {
		t.Fatalf("pct = %v, want 50", got)
	}
	empty := &RolloutStatus{Rings: []*RingState{{State: ringPassed}, {State: ringPending}}}
	if got := rolloutPct(empty); got != 50 {
		t.Fatalf("empty-membership pct = %v, want 50 (1 of 2 rings passed)", got)
	}
}
