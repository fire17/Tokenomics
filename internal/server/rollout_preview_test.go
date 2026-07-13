package server

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

// ringDeployPostStatus issues an authenticated admin POST and asserts only the status
// code — for the error paths, where decoding a success body would be the wrong shape.
func ringDeployPostStatus(t *testing.T, ts *httptest.Server, path, body string, wantCode int) {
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
	if resp.StatusCode != wantCode {
		t.Fatalf("POST %s = %d, want %d", path, resp.StatusCode, wantCode)
	}
}

// W-ROLL: preview (VAL-ROLL-005), manual rollback (VAL-ROLL-009), pct canary rings and
// scheduled starts. Every test pins a way these could mislead an operator mid-incident.

// TestRolloutPreview_AgreesWithCreate is the whole point of a dry-run. A preview that
// reasons about the blast radius SEPARATELY from the real create will eventually
// disagree with it — and it will be believed exactly when it is wrong, because it is
// consulted precisely before the scary deploys. So: for the same body, the preview's
// would_park verdict must equal what create actually does.
func TestRolloutPreview_AgreesWithCreate(t *testing.T) {
	body := `{"config_id":"cfg1","rev":"rev2","target":"dev:d1","rings":[{"name":"ring0","selector":"*"}]}`

	// Preview says: this parks (the ring is the whole fleet).
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedDev(t, mem, "d1", "eng")
	seedDev(t, mem, "d2", "ops")
	pv := ringDeployPost(t, ts, "/v1/rollouts/preview", body, http.StatusOK)

	if pv["would_park"] != true || pv["fleet_wide"] != true {
		t.Fatalf("preview called a whole-fleet ring scoped: %v", pv)
	}
	if pv["reach"] != float64(2) {
		t.Errorf("reach = %v, want 2 (the ring resolves to every device)", pv["reach"])
	}

	// Create, same body, same fleet: it must actually park (202 + pending).
	out := ringDeployPost(t, ts, "/v1/rollouts", body, http.StatusAccepted)
	if out["pending"] != true {
		t.Fatalf("preview promised a park and create ran it anyway: %v", out)
	}
}

// TestRolloutPreview_WritesNothing: the endpoint is deliberately exempt from CSRF and
// idempotency BECAUSE it writes nothing. If it ever stored a rollout, that exemption
// would silently become an unauthenticated write path.
func TestRolloutPreview_WritesNothing(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedDev(t, mem, "d1", "eng")

	ringDeployPost(t, ts, "/v1/rollouts/preview",
		`{"config_id":"cfg1","rev":"rev2","target":"team:eng"}`, http.StatusOK)

	list := ringDeployGet(t, ts, "/v1/rollouts")
	if list["count"] != float64(0) {
		t.Fatalf("preview created a rollout — its CSRF/idempotency exemption is now a write hole: %v", list)
	}
}

// TestRolloutPct_CanaryIsDeterministicAndNonEmpty pins the two ways a percent ring
// goes wrong:
//
//  1. NON-DETERMINISM. If the 10% is a different 10% on each resolve, the ring's
//     applied/failed tallies count different devices every tick and the thresholds
//     become noise.
//  2. ROUNDING TO ZERO. A canary that rounds down to no devices is VACUOUSLY
//     successful — it passes instantly and promotes to the next ring, which is the
//     exact opposite of what a canary is for. Any pct in (0,1) keeps at least one.
func TestRolloutPct_CanaryIsDeterministicAndNonEmpty(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	for _, id := range []string{"d1", "d2", "d3", "d4"} {
		seedDev(t, mem, id, "eng")
	}

	// 1% of 4 devices rounds down to 0 — it must still canary ONE device.
	pv := ringDeployPost(t, ts, "/v1/rollouts/preview",
		`{"config_id":"cfg1","rev":"rev2","target":"*","rings":[{"name":"canary","selector":"*","pct":0.01}]}`,
		http.StatusOK)
	rings := pv["rings"].([]any)
	canary := rings[0].(map[string]any)
	if canary["count"] != float64(1) {
		t.Fatalf("a 1%% canary of 4 devices selected %v devices — a zero-device canary passes vacuously: %v",
			canary["count"], canary)
	}

	// Deterministic: the same request resolves to the same device, every time.
	first := canary["members"].([]any)[0]
	for i := 0; i < 3; i++ {
		again := ringDeployPost(t, ts, "/v1/rollouts/preview",
			`{"config_id":"cfg1","rev":"rev2","target":"*","rings":[{"name":"canary","selector":"*","pct":0.01}]}`,
			http.StatusOK)
		got := again["rings"].([]any)[0].(map[string]any)["members"].([]any)[0]
		if got != first {
			t.Fatalf("the canary moved between resolves (%v then %v) — ring tallies would count different devices each tick", first, got)
		}
	}
}

// TestRolloutPct_FullPercentRingStillParksBehindFourEyes: pct:1.0 reaches every device.
// It never spells "*" and its ring selector may be a scoped-looking team — but reach is
// reach, and the gate measures reach (VAL-ROLL-010).
func TestRolloutPct_FullPercentRingStillParksBehindFourEyes(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedDev(t, mem, "d1", "eng")
	seedDev(t, mem, "d2", "eng")

	out := ringDeployPost(t, ts, "/v1/rollouts",
		`{"config_id":"cfg1","rev":"rev2","target":"team:eng","rings":[{"name":"all","selector":"team:eng","pct":1.0}]}`,
		http.StatusAccepted)
	if out["pending"] != true {
		t.Fatalf("a pct:1.0 ring covering the fleet went ACTIVE on one approver: %v", out)
	}
}

// TestRolloutPct_PartialCanaryIsNotFleetWide is the other half — the gate must not
// become a blanket four-eyes. A canary that reaches SOME devices is scoped and keeps
// the fast path, even when its selector is "*".
func TestRolloutPct_PartialCanaryIsNotFleetWide(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	for _, id := range []string{"d1", "d2", "d3", "d4"} {
		seedDev(t, mem, id, "eng")
	}

	// target "team:eng" resolves to all 4 — so this WOULD be fleet-wide via the target.
	// Use a dev: target so only the ring's 25% carries the reach.
	out := ringDeployPost(t, ts, "/v1/rollouts",
		`{"config_id":"cfg1","rev":"rev2","target":"dev:d1","rings":[{"name":"canary","selector":"*","pct":0.25}]}`,
		http.StatusCreated)
	if out["pending"] == true {
		t.Fatalf("a 25%% canary was parked behind four-eyes — the gate became a blanket: %v", out)
	}
	if out["state"] != RolloutRunning {
		t.Fatalf("state = %v, want running", out["state"])
	}
}

// TestRolloutRollback_IsIdempotentByState: someone hitting rollback twice during an
// incident must not get an error that reads like "it didn't work". The desired state is
// already true — say so.
func TestRolloutRollback_IsIdempotentByState(t *testing.T) {
	_, mem, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	seedDev(t, mem, "d1", "eng")
	seedDev(t, mem, "d9", "ops") // keeps team:eng a strict subset → scoped fast path

	created := ringDeployPost(t, ts, "/v1/rollouts",
		`{"config_id":"cfg1","rev":"rev2","target":"team:eng","rings":[{"name":"ring0","selector":"team:eng"}]}`,
		http.StatusCreated)
	id := created["id"].(string)

	first := ringDeployPost(t, ts, "/v1/rollouts/"+id+"/rollback", `{}`, http.StatusOK)
	if first["state"] != RolloutRolledBack {
		t.Fatalf("state after rollback = %v, want rolled_back", first["state"])
	}
	second := ringDeployPost(t, ts, "/v1/rollouts/"+id+"/rollback", `{}`, http.StatusOK)
	if second["state"] != RolloutRolledBack {
		t.Fatalf("a second rollback did not report the already-true state: %v", second)
	}
}

// TestRolloutRollback_UnknownIs404 — rolling back a rollout that does not exist is a
// mistake worth reporting, not a silent success.
func TestRolloutRollback_UnknownIs404(t *testing.T) {
	_, _, ts, _ := ringDeployHarness(t, ringDeployBase(t))
	ringDeployPostStatus(t, ts, "/v1/rollouts/rollout-nope/rollback", `{}`, http.StatusNotFound)
}

// TestRolloutStartAt_DefersTheDeployButNotTheApproval is the scheduling honesty rule.
// A scheduled rollout must NOT report itself running before it has touched anything —
// and, more importantly, scheduling must not become a way to defer four-eyes: the
// approval is queued at CREATE time. An approval collected after a deploy has begun
// approves nothing.
func TestRolloutStartAt_DefersTheDeployButNotTheApproval(t *testing.T) {
	t0 := ringDeployBase(t)
	_, mem, ts, _ := ringDeployHarness(t, t0)
	seedDev(t, mem, "d1", "eng")
	seedDev(t, mem, "d9", "ops")

	future := t0.Add(2 * time.Hour).UTC().Format(time.RFC3339)

	// Scoped + scheduled: parks pending, no ring entered, no approval needed.
	out := ringDeployPost(t, ts, "/v1/rollouts",
		`{"config_id":"cfg1","rev":"rev2","target":"team:eng","start_at":"`+future+`"}`,
		http.StatusAccepted)
	if out["state"] != RolloutPending {
		t.Fatalf("a scheduled rollout reported state %v before its window — it has deployed to nobody", out["state"])
	}
	if out["approval_id"] != "" {
		t.Errorf("a scoped scheduled rollout queued a four-eyes approval it does not need: %v", out["approval_id"])
	}

	// Fleet-wide + scheduled: the approval is queued NOW, not at the window.
	fw := ringDeployPost(t, ts, "/v1/rollouts",
		`{"config_id":"cfg1","rev":"rev2","target":"*","start_at":"`+future+`"}`,
		http.StatusAccepted)
	if fw["approval_id"] == nil || fw["approval_id"] == "" {
		t.Fatalf("a scheduled FLEET-WIDE rollout deferred its four-eyes approval to deploy time: %v", fw)
	}
}
