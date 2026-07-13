package server

import (
	"context"
	"net/http"
	"testing"

	"tokenomics/internal/store"
)

// TestCreateRollout_RingSelectorThatIsTheWholeFleet_ParksBehindFourEyes closes the
// RING BACK DOOR into VAL-ROLL-010 — the same hole as the whole-fleet team, reached
// through the other door.
//
// The four-eyes gate measured `body.Target`. But Target is not what a rollout
// DEPLOYS TO: startRollout resolves each RING's selector (rollout.go, "Snapshot
// membership for ALL rings up front"), and the rings are the actual reach. So a
// rollout could name a single device as its target — the narrowest blast radius the
// API can express, and one that sails through the gate as obviously-scoped — while
// carrying a ring whose selector is "*". One approver, whole fleet, and the audit row
// says `target: dev:d1`.
//
// This is the identical bug class main fixed for target SPELLING (a team that is the
// whole fleet), reappearing one field over: the gate must measure what a mutation
// REACHES, and reach is the union over rings, not the target string.
//
// Red-proof: gate on body.Target alone and this answers 201 running.
func TestCreateRollout_RingSelectorThatIsTheWholeFleet_ParksBehindFourEyes(t *testing.T) {
	t0 := ringDeployBase(t)
	_, mem, ts, _ := ringDeployHarness(t, t0)

	seedDev(t, mem, "d1", "eng")
	seedDev(t, mem, "d2", "ops")

	// Target is ONE device — maximally scoped by any reading of the request. The ring
	// is the entire fleet.
	out := ringDeployPost(t, ts, "/v1/rollouts",
		`{"config_id":"cfg1","rev":"rev2","target":"dev:d1","rings":[{"name":"ring0","selector":"*"}]}`,
		http.StatusAccepted)

	if out["pending"] != true {
		t.Fatalf("a rollout whose RING is the whole fleet went ACTIVE on one approver: %v", out)
	}
	if out["approval_id"] == nil || out["approval_id"] == "" {
		t.Fatalf("no four-eyes approval queued for a fleet-wide ring: %v", out)
	}
}

// TestCreateRollout_RingOutsideTeamScope_IsForbidden closes the authorization half of
// the same back door. CanTarget was applied to body.Target only, so a team-scoped
// admin could name their OWN team as the target (authorized) and carry a ring
// selecting a DIFFERENT team — deploying into a team they have no scope over, with
// the authorization check looking the other way.
//
// Every selector that resolves to devices must be authorized, not just the one the
// request calls "target".
func TestCreateRollout_RingOutsideTeamScope_IsForbidden(t *testing.T) {
	e := newRBACEnv(t)
	ctx := context.Background()
	for _, d := range []struct{ id, team string }{{"dev-red", "red"}, {"dev-blue", "blue"}} {
		if _, err := e.srv.store.CreateDev(ctx, store.Dev{DevID: d.id, TeamID: d.team, Status: "active"}); err != nil {
			t.Fatalf("create %s: %v", d.id, err)
		}
	}
	cookie, csrf := seedTeamAdmin(t, e, "red-lead", "red")

	// Target is the admin's OWN team (authorized). The ring reaches into "blue".
	rec := e.do(http.MethodPost, "/v1/rollouts", cookie, csrf,
		`{"config_id":"cfg1","rev":"rev2","target":"team:red","rings":[{"name":"ring0","selector":"team:blue"}]}`)

	if rec.Code != http.StatusForbidden {
		t.Fatalf("a team-scoped admin deployed into another team via a ring selector: got %d, want 403 (body: %s)",
			rec.Code, rec.Body.String())
	}
}
