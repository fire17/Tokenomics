package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// VAL-DEPLOY-RING-001 evidence. Dossier: .deify/revamp-A1-server-plane.md:12
// (gap 5 — "scoped deploy returns {"deployed":true} with NO rollout transition;
// Ring accepted never used (rbac_ops.go:89)") + :29 (verdict C — deploy =
// biggest half-model). These tests drive the REAL API surface: a scoped deploy
// enters the ring/wave engine (never a bare {"deployed":true}), ring transitions
// land as durable DeployRecord rows that survive a store reload (VAL-SEAM-STORE
// tie — an in-memory-only fake cannot pass the reload leg), and a regression
// signal auto-rolls-back. The clock is the TOKENOMICS_NOW discipline: the env
// pin seeds the base instant when set, and all dwell advancement goes through
// the injected deterministic clock (the server plane's Config.Now seam — it has
// no env clock of its own).

// ringDeployBase resolves the deterministic base instant: TOKENOMICS_NOW when
// set (the product-wide clock pin), else a fixed date. Never time.Now.
func ringDeployBase(t *testing.T) time.Time {
	t.Helper()
	if v := os.Getenv("TOKENOMICS_NOW"); v != "" {
		tt, err := time.Parse(time.RFC3339, v)
		if err != nil {
			t.Fatalf("TOKENOMICS_NOW %q: %v", v, err)
		}
		return tt.UTC()
	}
	return time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
}

// ringDeployHarness builds a server over a fresh Memory store with HeaderAuth
// (so the real HTTP surface is exercisable) and a mutable pinned clock.
func ringDeployHarness(t *testing.T, start time.Time) (*Server, *store.Memory, *httptest.Server, func(time.Time)) {
	t.Helper()
	mem, err := store.New()
	if err != nil {
		t.Fatalf("store.New: %v", err)
	}
	clock := start
	getNow := func() time.Time { return clock }
	mem.SetNow(getNow)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Config{Store: mem, Auth: HeaderAuth, Logger: quiet, Now: getNow})
	ts := httptest.NewServer(srv)
	t.Cleanup(ts.Close)
	return srv, mem, ts, func(tt time.Time) { clock = tt }
}

// ringDeployPost issues an authenticated admin POST and decodes the JSON reply.
func ringDeployPost(t *testing.T, ts *httptest.Server, path, body string, wantCode int) map[string]any {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, ts.URL+path, bytes.NewReader([]byte(body)))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("X-Dev-Role", "Admin")
	req.Header.Set("X-Dev-Sub", "alice")
	req.Header.Set("Content-Type", "application/json")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantCode {
		t.Fatalf("POST %s = %d, want %d; body=%s", path, resp.StatusCode, wantCode, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s: %v (%s)", path, err, raw)
	}
	return out
}

// ringDeployGet fetches an authenticated admin GET and decodes the JSON reply.
func ringDeployGet(t *testing.T, ts *httptest.Server, path string) map[string]any {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, ts.URL+path, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("X-Dev-Role", "Admin")
	req.Header.Set("X-Dev-Sub", "alice")
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s = %d; body=%s", path, resp.StatusCode, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s: %v (%s)", path, err, raw)
	}
	return out
}

// deployRows filters deploy history to (mode, ring) matches.
func deployRows(t *testing.T, mem *store.Memory, mode, ring string) []store.DeployRecord {
	t.Helper()
	hist, err := mem.DeployHistory(context.Background())
	if err != nil {
		t.Fatalf("DeployHistory: %v", err)
	}
	out := make([]store.DeployRecord, 0, len(hist))
	for _, h := range hist {
		if h.Mode == mode && (ring == "" || h.Ring == ring) {
			out = append(out, h)
		}
	}
	return out
}

// reloadStore snapshots mem to a file and loads it into a FRESH Memory store —
// the durable-store reload leg (VAL-SEAM-STORE tie). An in-memory-only fake
// would lose the DeployRecord rows here.
func reloadStore(t *testing.T, mem *store.Memory) *store.Memory {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	if err := mem.WriteSnapshotFile(path); err != nil {
		t.Fatalf("WriteSnapshotFile: %v", err)
	}
	fresh, err := store.New()
	if err != nil {
		t.Fatalf("store.New (reload): %v", err)
	}
	if err := fresh.LoadSnapshotFile(path); err != nil {
		t.Fatalf("LoadSnapshotFile: %v", err)
	}
	return fresh
}

// TestDeployRing_ScopedDeploy_RealRolloutTransition proves POST /v1/deploy with
// a scoped target starts a REAL rollout — ring0 entered, a Mode="rollout"
// DeployRecord tagged with the request's Ring name — and never answers a bare
// {"deployed":true} with no recorded transition (dossier gap 5).
func TestDeployRing_ScopedDeploy_RealRolloutTransition(t *testing.T) {
	t0 := ringDeployBase(t)
	_, mem, ts, _ := ringDeployHarness(t, t0)
	seedDev(t, mem, "d1", "eng")
	// An out-of-scope device keeps team:eng a STRICT SUBSET of the fleet — a
	// target that resolved to the whole fleet would (correctly) park behind the
	// fleet-wide-effect four-eyes gate (VAL-ROLL-010) instead of deploying.
	seedDev(t, mem, "d9", "ops")

	out := ringDeployPost(t, ts, "/v1/deploy",
		`{"target":"team:eng","version":"rev2","ring":"canary"}`, http.StatusOK)

	if out["deployed"] != true {
		t.Fatalf("deployed = %v, want true", out["deployed"])
	}
	id, _ := out["rollout_id"].(string)
	if id == "" {
		t.Fatalf("scoped deploy returned no rollout_id — bare {\"deployed\":true} is forbidden: %v", out)
	}
	ro, _ := out["rollout"].(map[string]any)
	if ro == nil || ro["state"] != RolloutRunning {
		t.Fatalf("rollout view = %v, want state=running", out["rollout"])
	}
	rings, _ := ro["rings"].([]any)
	if len(rings) != 1 {
		t.Fatalf("rings = %v, want 1 synthesized ring", ro["rings"])
	}
	r0, _ := rings[0].(map[string]any)
	if r0["name"] != "canary" || r0["state"] != ringActive {
		t.Fatalf("ring0 = %v, want name=canary state=active (Ring field drives the ring)", r0)
	}
	// The transition is DURABLE: a Mode="rollout" DeployRecord tagged with the ring.
	rows := deployRows(t, mem, "rollout", "canary")
	if len(rows) != 1 || rows[0].Rev != "rev2" || rows[0].Target != "team:eng" {
		t.Fatalf("rollout deploy rows = %+v, want 1 row rev2/team:eng ring=canary", rows)
	}
	// A bare device-id target maps into the dev: selector grammar and still rolls.
	out2 := ringDeployPost(t, ts, "/v1/deploy", `{"target":"d1","version":"rev2"}`, http.StatusOK)
	if out2["rollout_id"] == "" || out2["rollout_id"] == nil {
		t.Fatalf("bare dev-id scoped deploy returned no rollout: %v", out2)
	}
	if got := deployRows(t, mem, "rollout", "ring0"); len(got) != 1 {
		t.Fatalf("default-ring rows = %+v, want 1 (name defaults to ring0)", got)
	}
}

// TestDeployRing_TransitionsPersistAndAutoRollback is the full VAL-DEPLOY-RING-001
// Evidence clause: a ringed deploy started over the API advances ring0→ring1→
// complete as dwell windows elapse on the deterministic clock, every ring
// transition lands as a DeployRecord row that survives a store reload, and an
// injected regression signal auto-rolls-back a subsequent rollout — the rollback
// recorded and reload-durable too.
func TestDeployRing_TransitionsPersistAndAutoRollback(t *testing.T) {
	t0 := ringDeployBase(t)
	srv, mem, ts, setNow := ringDeployHarness(t, t0)
	ctx := context.Background()

	seedDev(t, mem, "c1", "canary")
	seedDev(t, mem, "f1", "eng")
	seedDev(t, mem, "f2", "eng")
	// o1 keeps the two rings a STRICT SUBSET of the fleet. Without it, canary+eng cover
	// every enrolled device, and the rollout is — correctly — fleet-wide: it parks behind
	// four-eyes (VAL-ROLL-010 measures what a rollout REACHES, and reach is the union over
	// rings, not the target label). This test is about ring TRANSITIONS, not the gate, so
	// it seeds a fleet the rings do not exhaust. The gate itself is proven in
	// rollout_ring_reach_test.go, including the exploit it exists to stop.
	seedDev(t, mem, "o1", "ops")

	// Start a two-ring deploy over the REAL API surface.
	out := ringDeployPost(t, ts, "/v1/rollouts", `{
		"config_id": "cfg", "rev": "rev2", "target": "team:eng",
		"rings": [
			{"name": "ring0", "selector": "team:canary", "dwell_s": 60},
			{"name": "ring1", "selector": "team:eng",    "dwell_s": 60}
		]}`, http.StatusCreated)
	id, _ := out["id"].(string)
	if id == "" || out["state"] != RolloutRunning || out["current_ring"] != float64(0) {
		t.Fatalf("create = %v, want running at ring0", out)
	}
	if rows := deployRows(t, mem, "rollout", "ring0"); len(rows) != 1 {
		t.Fatalf("ring0 enter not recorded: %+v", rows)
	}

	// Ring0 applies but dwell has not elapsed → no transition yet.
	seedReport(t, mem, "c1", "rev2", t0, true, 0)
	setNow(t0.Add(30 * time.Second))
	srv.evaluateRollouts(ctx, t0.Add(30*time.Second))
	if rows := deployRows(t, mem, "rollout", "ring1"); len(rows) != 0 {
		t.Fatalf("ring1 entered before dwell elapsed")
	}

	// Dwell elapses on the deterministic clock → ring0 passes, ring1 enters and
	// the transition is recorded on the DeployRecord history.
	t1 := t0.Add(90 * time.Second)
	setNow(t1)
	srv.evaluateRollouts(ctx, t1)
	view := ringDeployGet(t, ts, "/v1/rollouts/"+id)
	if view["current_ring"] != float64(1) || view["state"] != RolloutRunning {
		t.Fatalf("post-dwell view = state=%v ring=%v, want running at ring1", view["state"], view["current_ring"])
	}
	if rows := deployRows(t, mem, "rollout", "ring1"); len(rows) != 1 {
		t.Fatalf("ring1 enter not recorded on DeployRecord history")
	}

	// Whole fleet applies; second dwell elapses → complete.
	for _, d := range []string{"c1", "f1", "f2"} {
		seedReport(t, mem, d, "rev2", t1, true, 0)
	}
	t2 := t1.Add(90 * time.Second)
	setNow(t2)
	srv.evaluateRollouts(ctx, t2)
	view = ringDeployGet(t, ts, "/v1/rollouts/"+id)
	if view["state"] != RolloutComplete {
		t.Fatalf("final state = %v, want complete", view["state"])
	}

	// PERSISTENCE (VAL-SEAM-STORE tie): both ring transitions survive a reload
	// into a FRESH store — an in-memory-only fake cannot satisfy this.
	fresh := reloadStore(t, mem)
	for _, ring := range []string{"ring0", "ring1"} {
		hist, err := fresh.DeployHistory(ctx)
		if err != nil {
			t.Fatalf("reloaded DeployHistory: %v", err)
		}
		found := false
		for _, h := range hist {
			if h.Mode == "rollout" && h.Ring == ring && h.Rev == "rev2" {
				found = true
			}
		}
		if !found {
			t.Fatalf("ring transition %s lost across store reload", ring)
		}
	}

	// REGRESSION → AUTO-ROLLBACK: a second rollout on rev3; one of two members
	// reports violations (failedFrac 0.5 ≥ default failure threshold 0.5).
	out2 := ringDeployPost(t, ts, "/v1/rollouts",
		`{"config_id":"cfg","rev":"rev3","target":"team:eng","rings":[{"name":"ring0","selector":"team:eng","dwell_s":60}]}`,
		http.StatusCreated)
	id2, _ := out2["id"].(string)
	t3 := t2.Add(time.Second)
	seedReport(t, mem, "f1", "rev3", t3, false, 2) // regression signal: violations
	setNow(t3)
	srv.evaluateRollouts(ctx, t3)
	view2 := ringDeployGet(t, ts, "/v1/rollouts/"+id2)
	if view2["state"] != RolloutRolledBack {
		t.Fatalf("regressed rollout state = %v, want rolled_back", view2["state"])
	}
	reason, _ := view2["reason"].(string)
	if reason == "" {
		t.Fatalf("rollback recorded no reason")
	}
	rbRows := deployRows(t, mem, "rollback", "")
	if len(rbRows) != 1 || rbRows[0].Rev != "rev3" {
		t.Fatalf("rollback rows = %+v, want 1 row on rev3", rbRows)
	}
	// The rollback row is reload-durable too.
	fresh2 := reloadStore(t, mem)
	hist2, err := fresh2.DeployHistory(ctx)
	if err != nil {
		t.Fatalf("reloaded DeployHistory: %v", err)
	}
	found := false
	for _, h := range hist2 {
		if h.Mode == "rollback" && h.Rev == "rev3" {
			found = true
		}
	}
	if !found {
		t.Fatalf("rollback row lost across store reload")
	}
}
