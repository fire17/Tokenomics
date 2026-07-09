package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// desiredUnit pulls devID's full signed DesiredState over /v1/desired.
func (e *releaseEnv) desiredUnit(t *testing.T, devID string) wire.DesiredState {
	t.Helper()
	r, _ := http.NewRequest("GET", e.ts.URL+"/v1/desired", nil)
	r.Header.Set("X-Dev-ID", devID)
	resp, err := e.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("GET /v1/desired: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/desired = %d", resp.StatusCode)
	}
	var out struct {
		Desired wire.DesiredState `json:"desired"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode desired: %v", err)
	}
	return out.Desired
}

// freeze posts the emergency kill-switch and returns the queued approval id (the
// four-eyes path: no freeze is applied until a DISTINCT approver co-signs).
func (e *releaseEnv) freeze(t *testing.T, sub string, ttlS int) string {
	t.Helper()
	resp := e.adminPOST(t, "/v1/freeze", sub, map[string]any{"ttl_s": ttlS, "reason": "test"})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /v1/freeze = %d, want 202 pending", resp.StatusCode)
	}
	var out struct {
		ApprovalID string `json:"approval_id"`
		Op         string `json:"op"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode freeze: %v", err)
	}
	if out.Op != store.OpFreeze || out.ApprovalID == "" {
		t.Fatalf("freeze body = %+v, want pending freeze approval", out)
	}
	return out.ApprovalID
}

// TestFreeze_ReachesDesiredUnit_OnCoSign is the server half of the kill-switch's
// agent path: the four-eyes freeze co-sign attaches a signed FreezeRef into every
// device's DesiredState (re-signed by the online sub-key, Version bumped) so a
// polling `agent run` reads it and goes read-only. It also proves four-eyes is
// intact — no freeze lands before the DISTINCT second approver co-signs.
func TestFreeze_ReachesDesiredUnit_OnCoSign(t *testing.T) {
	e := newReleaseEnv(t)

	before := e.desiredUnit(t, "dev-alice")
	if before.Freeze != nil {
		t.Fatalf("device already frozen at baseline: %+v", before.Freeze)
	}

	apprID := e.freeze(t, "admin-1", 3600)

	// Four-eyes: nothing applied on the initiator's sign-off alone.
	if mid := e.desiredUnit(t, "dev-alice"); mid.Freeze != nil {
		t.Fatalf("freeze applied before co-sign (four-eyes broken): %+v", mid.Freeze)
	}

	// Distinct second approver co-signs → issueFreeze → applyFreezeRef.
	appr := e.adminPOST(t, "/v1/approvals/"+apprID+"/approve", "admin-2", nil)
	if appr.StatusCode != http.StatusOK {
		appr.Body.Close()
		t.Fatalf("co-sign = %d, want 200", appr.StatusCode)
	}
	appr.Body.Close()

	after := e.desiredUnit(t, "dev-alice")
	if after.Freeze == nil {
		t.Fatal("DesiredState.Freeze nil after co-sign — agent would never go read-only")
	}
	if after.Freeze.ID != "freeze-"+apprID {
		t.Errorf("freeze id = %q, want freeze-%s", after.Freeze.ID, apprID)
	}
	if after.Freeze.TTLExpiresAt.IsZero() {
		t.Errorf("freeze TTL not set: %v", after.Freeze.TTLExpiresAt)
	}
	if after.Version <= before.Version {
		t.Errorf("desired version not bumped: before=%d after=%d", before.Version, after.Version)
	}
	// The re-issued unit must still verify against the online sub-key (the store
	// serves it as-is; a broken re-sign would make every agent reject the freeze).
	if err := after.Verify(e.fx.SubKeyPub); err != nil {
		t.Fatalf("re-signed frozen desired fails sub-key verify: %v", err)
	}
}
