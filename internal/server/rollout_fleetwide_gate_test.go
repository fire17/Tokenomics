package server

import (
	"net/http"
	"testing"
)

// TestCreateRollout_TeamThatIsTheWholeFleet_ParksBehindFourEyes closes the hole a
// flip-wave audit found (VAL-ROLL-010, board #16): handleCreateRollout was the one
// fleet-reaching mutation still deciding four-eyes by SPELLING (`body.Target == "*"`)
// instead of by EFFECT (fleetWideEffect over the resolved member set).
//
// The exploit needed no "*": address a team that happens to contain every device —
// which is exactly what an org-default auto-join team (VAL-TEAM-006) produces — and
// the literal test waves it through. CanTarget cannot save you: it returns true for
// ANY target once the principal has fleet scope. One approver, whole fleet.
//
// Red-proof: with the literal gate restored, `team:eng` below answers 200 running.
func TestCreateRollout_TeamThatIsTheWholeFleet_ParksBehindFourEyes(t *testing.T) {
	t0 := ringDeployBase(t)
	_, mem, ts, _ := ringDeployHarness(t, t0)

	// EVERY device is in team:eng — the team IS the fleet, without spelling "*".
	seedDev(t, mem, "d1", "eng")
	seedDev(t, mem, "d2", "eng")

	out := ringDeployPost(t, ts, "/v1/rollouts",
		`{"config_id":"cfg1","rev":"rev2","target":"team:eng","rings":[{"name":"ring0","selector":"team:eng"}]}`,
		http.StatusAccepted)

	if out["pending"] != true {
		t.Fatalf("a team resolving to the whole fleet went ACTIVE on one approver: %v", out)
	}
	if out["approval_id"] == nil || out["approval_id"] == "" {
		t.Fatalf("no four-eyes approval queued: %v", out)
	}
	// The audit records what was REQUESTED, not the "*" the gate decided it amounts to.
	if out["target"] != "team:eng" {
		t.Errorf("target = %v, want the requested team (an auditor must see the real ask)", out["target"])
	}
}

// TestCreateRollout_ScopedTeam_StillRunsImmediately is the other half: the gate must
// not become a blanket four-eyes on every rollout. A team that is a STRICT SUBSET of
// the fleet keeps the fast path.
func TestCreateRollout_ScopedTeam_StillRunsImmediately(t *testing.T) {
	t0 := ringDeployBase(t)
	_, mem, ts, _ := ringDeployHarness(t, t0)

	seedDev(t, mem, "d1", "eng")
	seedDev(t, mem, "d9", "ops") // out of scope → team:eng is a strict subset

	// 201 Created + state=running is the scoped fast path (the fleet-wide path answers
	// 202 Accepted + pending, above).
	out := ringDeployPost(t, ts, "/v1/rollouts",
		`{"config_id":"cfg1","rev":"rev2","target":"team:eng","rings":[{"name":"ring0","selector":"team:eng"}]}`,
		http.StatusCreated)

	if out["pending"] == true {
		t.Fatalf("a scoped team rollout was parked behind four-eyes: %v", out)
	}
	if out["state"] != RolloutRunning {
		t.Fatalf("state = %v, want running (scoped rollouts start immediately)", out["state"])
	}
	if out["approval_id"] != "" {
		t.Errorf("approval_id = %v, want empty (no four-eyes on a strict-subset target)", out["approval_id"])
	}
}
