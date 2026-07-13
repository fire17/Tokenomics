package server

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// W-FOUND scaffolding self-verification (mission-003): the single
// fleet-wide-effect gate (VAL-ROLL-010), the strict usage.daily_series reader
// (VAL-ANOM-001/VAL-DAILY-001 substrate), the retention sweeper plumbing
// (VAL-ORG-005A), and the stub route surface (registered, wrapped, 501).

// ---- fleetWideEffect: the equality rule -------------------------------------

func TestFleetWideEffect_EqualityRule(t *testing.T) {
	base := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	srv, mem, _, _ := ringDeployHarness(t, base)
	ctx := context.Background()
	seedDev(t, mem, "a", "eng")
	seedDev(t, mem, "b", "eng")
	seedDev(t, mem, "c", "ops")

	if !srv.fleetWideEffect(ctx, []string{"a", "b", "c"}) {
		t.Fatal("full-fleet set not detected as fleet-wide")
	}
	if srv.fleetWideEffect(ctx, []string{"a", "b"}) {
		t.Fatal("one device SHORT of the fleet must NOT park (the rule is a rule, not a rounding)")
	}
	if !srv.fleetWideEffect(ctx, []string{"a", "b", "c", "ghost"}) {
		t.Fatal("a superset covering the fleet is fleet-wide")
	}

	// Empty fleet: nothing addressable, never fleet-wide.
	empty, err := store.New()
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv2 := New(Config{Store: empty, Auth: HeaderAuth, Logger: quiet})
	if srv2.fleetWideEffect(ctx, nil) {
		t.Fatal("empty fleet reported fleet-wide")
	}
}

// ---- the gate at its call sites ---------------------------------------------

// A team target that RESOLVES to the whole fleet parks pending behind a
// distinct-approver approval (the VAL-ROLL-010 bypass case: team == fleet), and
// the engine promotes the parked rollout once co-signed.
func TestDeploy_FleetCoveringTeamParksPending_ThenCoSignStarts(t *testing.T) {
	base := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	srv, mem, ts, _ := ringDeployHarness(t, base)
	ctx := context.Background()
	seedDev(t, mem, "d1", "eng")
	seedDev(t, mem, "d2", "eng") // the WHOLE fleet is team eng

	out := ringDeployPost(t, ts, "/v1/deploy",
		`{"target":"team:eng","version":"rev2"}`, http.StatusAccepted)
	if out["pending"] != true || out["approval_id"] == nil || out["rollout_id"] == nil {
		t.Fatalf("fleet-covering team deploy = %v, want pending+approval_id+rollout_id", out)
	}
	if out["note"] != fleetWideNote {
		t.Fatalf("note = %q, want the stated fleet-wide rule", out["note"])
	}

	// Same-principal co-sign refused (four-eyes distinctness).
	apprID, _ := out["approval_id"].(string)
	if _, err := mem.ResolveApproval(ctx, apprID, "alice", "approve"); err != store.ErrSelfApproval {
		t.Fatalf("self-approve = %v, want ErrSelfApproval", err)
	}
	// A DISTINCT approver applies; the engine tick promotes the parked rollout.
	if _, err := mem.ResolveApproval(ctx, apprID, "bob", "approve"); err != nil {
		t.Fatalf("distinct approve: %v", err)
	}
	srv.evaluateRollouts(ctx, base.Add(time.Second))
	roID, _ := out["rollout_id"].(string)
	view := ringDeployGet(t, ts, "/v1/rollouts/"+roID)
	if view["state"] != RolloutRunning {
		t.Fatalf("rollout state after co-sign+tick = %v, want running", view["state"])
	}
}

// A one-device fleet makes ANY assignment fleet-wide: the dev: path parks
// pending behind OpAssign instead of activating.
func TestAssignment_WholeFleetSingleDevParksPending(t *testing.T) {
	base := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	_, mem, ts, _ := ringDeployHarness(t, base)
	ctx := context.Background()
	seedDev(t, mem, "only", "eng") // fleet of ONE

	rev, _, err := mem.SaveConfig(ctx, "cfg", []byte(`{"version":1}`), "alice")
	if err != nil {
		t.Fatalf("SaveConfig: %v", err)
	}
	out := ringDeployPost(t, ts, "/v1/assignments",
		`{"target":"dev:only","config_id":"`+rev.ConfigID+`","rev":"`+rev.Rev+`","deploy":{"mode":"manual"}}`,
		http.StatusAccepted)
	if out["pending"] != true || out["note"] != fleetWideNote {
		t.Fatalf("whole-fleet dev assignment = %v, want pending with the stated rule", out)
	}
	// A second device makes the same target scoped again: activates immediately.
	seedDev(t, mem, "other", "ops")
	out2 := ringDeployPost(t, ts, "/v1/assignments",
		`{"target":"dev:only","config_id":"`+rev.ConfigID+`","rev":"`+rev.Rev+`","deploy":{"mode":"manual"}}`,
		http.StatusCreated)
	if out2["assignment"] == nil {
		t.Fatalf("scoped assignment = %v, want created active", out2)
	}
}

// ---- devDailySeries: strict shape validation --------------------------------

func TestDevDailySeries_StrictRejectNeverCoerce(t *testing.T) {
	mk := func(v any) store.Report {
		return store.Report{Fields: map[string]any{dailySeriesKey: v}}
	}
	// Conforming series (post-JSON shape: []any of map[string]any).
	good := []any{
		map[string]any{"date": "2026-07-12", "tokens": float64(100), "cost_usd": 0.5},
		map[string]any{"date": "2026-07-13", "tokens": float64(0), "cost_usd": float64(0)},
	}
	if pts, st := devDailySeries(mk(good)); st != dailySeriesOK || len(pts) != 2 {
		t.Fatalf("good series = %v/%d, want OK/2", st, len(pts))
	}
	// THE live fixture shape: []int{1,2,3} under the exact key — REJECTED.
	if _, st := devDailySeries(mk([]int{1, 2, 3})); st != dailySeriesMalformed {
		t.Fatalf("fixture []int series = %v, want malformed (never read positionally)", st)
	}
	// Unknown fields, bad dates, negatives: all rejected, never truncated.
	for name, v := range map[string]any{
		"unknown-field": []any{map[string]any{"date": "2026-07-12", "tokens": float64(1), "cost_usd": 0.1, "extra": 1}},
		"bad-date":      []any{map[string]any{"date": "12/07/2026", "tokens": float64(1), "cost_usd": 0.1}},
		"negative":      []any{map[string]any{"date": "2026-07-12", "tokens": float64(-1), "cost_usd": 0.1}},
		"not-a-list":    map[string]any{"date": "2026-07-12"},
		"float-tokens":  []any{map[string]any{"date": "2026-07-12", "tokens": 1.5, "cost_usd": 0.1}},
	} {
		if pts, st := devDailySeries(mk(v)); st != dailySeriesMalformed || pts != nil {
			t.Fatalf("%s = %v/%v, want malformed/nil", name, st, pts)
		}
	}
	// Absent / null / empty are silent absence, not malformed.
	if _, st := devDailySeries(store.Report{Fields: map[string]any{}}); st != dailySeriesAbsent {
		t.Fatalf("absent field = %v, want absent", st)
	}
	if _, st := devDailySeries(mk(nil)); st != dailySeriesAbsent {
		t.Fatalf("null field = %v, want absent", st)
	}
	if _, st := devDailySeries(mk([]any{})); st != dailySeriesAbsent {
		t.Fatalf("empty series = %v, want absent", st)
	}
}

// The REAL always-run fixture writes the malformed shape — prove the reader
// rejects it against the live seeded store, not a synthetic copy.
func TestDevDailySeries_RejectsTheLiveSeededFixture(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("store.Seed: %v", err)
	}
	rep, err := fx.Store.LatestReport(context.Background(), "dev-bob")
	if err != nil {
		t.Fatalf("LatestReport: %v", err)
	}
	if _, st := devDailySeries(rep); st != dailySeriesMalformed {
		t.Fatalf("seeded dev-bob daily_series = %v, want malformed (fixture writes []int{1,2,3})", st)
	}
}

// ---- retention sweeper plumbing ----------------------------------------------

func TestApplyRetention_PurgesByOrgSettings(t *testing.T) {
	base := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	srv, mem, _, _ := ringDeployHarness(t, base)
	ctx := context.Background()
	seedDev(t, mem, "d1", "eng")
	old := base.Add(-40 * 24 * time.Hour)
	if _, err := mem.UpsertReport(ctx, store.Report{DevID: "d1", GeneratedAt: old}); err != nil {
		t.Fatalf("UpsertReport: %v", err)
	}

	// Default settings (90d): nothing purged.
	if purged := srv.applyRetention(ctx); purged != 0 {
		t.Fatalf("default retention purge = %d, want 0", purged)
	}
	// Tighten usage_days to 30 and re-apply: the 40d-old report goes.
	set, _ := mem.OrgSettings(ctx)
	set.Retention.UsageDays = 30
	if err := mem.SetOrgSettings(ctx, set); err != nil {
		t.Fatalf("SetOrgSettings: %v", err)
	}
	if purged := srv.applyRetention(ctx); purged != 1 {
		t.Fatalf("30d retention purge = %d, want 1", purged)
	}
}

// ---- stub surface: registered, wrapped, honest 501 ---------------------------

func TestMission003Stubs_RegisteredAndGated(t *testing.T) {
	base := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	_, _, ts, _ := ringDeployHarness(t, base)

	reads := []string{
		"/v1/plans", "/v1/teams", "/v1/segments", "/v1/notifications",
		"/v1/activity", "/v1/org/settings", "/v1/reports/receipt",
		"/v1/fleet/anomalies", "/v1/fleet/usage/daily", "/v1/fleet/usage/unit",
		"/v1/fleet/compliance", "/v1/enroll/funnel", "/v1/econ/catalog",
		"/v1/econ/ledger", "/v1/fleet/nba",
	}
	for _, path := range reads {
		// Anonymous → 401 (the route EXISTS and is auth-gated, not 404).
		resp, err := ts.Client().Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Fatalf("anon GET %s = %d, want 401", path, resp.StatusCode)
		}
		// Authenticated admin → either an HONEST 501 (still scaffolded) or a real
		// answer (the handler landed). What must NEVER happen is 404 (the route fell
		// out of the table) or 5xx-other (a handler that panics or half-answers).
		//
		// This deliberately does NOT pin 501: handlers land one lane at a time, and a
		// guard that forces them to stay unimplemented would have to be weakened by
		// whoever lands the first one — which is how an authz assertion gets deleted in
		// passing. The load-bearing halves are the two that survive implementation:
		// the route is REGISTERED, and it is AUTH-GATED (401 above).
		req, _ := http.NewRequest(http.MethodGet, ts.URL+path, nil)
		req.Header.Set("X-Dev-Role", "Admin")
		req.Header.Set("X-Dev-Sub", "alice")
		resp2, err := ts.Client().Do(req)
		if err != nil {
			t.Fatalf("admin GET %s: %v", path, err)
		}
		resp2.Body.Close()
		switch {
		case resp2.StatusCode == http.StatusNotImplemented:
			// still a stub — honest
		case resp2.StatusCode >= 200 && resp2.StatusCode < 300:
			// landed — real answer
		default:
			t.Fatalf("admin GET %s = %d, want 501 (honest stub) or 2xx (landed handler) — never 404/5xx", path, resp2.StatusCode)
		}
	}
}
