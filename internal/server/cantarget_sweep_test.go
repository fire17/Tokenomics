package server

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"tokenomics/internal/store"
)

// VAL-CANTARGET-EVERYWHERE-001: every admin mutation that NAMES a device/team
// target routes through Principal.CanTarget, not the bimodal plain Can, so a
// delegated TeamAdmin is confined to its own team. The message-dev leg is proven
// by TestB2_MessageDevTeamScope; this file covers the remaining target-naming
// surfaces — device offboard and single-dev config assignment — and documents why
// the org-global config-rev CRUD legitimately stays on plain Can. All three run
// through the real cookie-session path (rbacEnv) because only it populates
// Principal.Teams.

// seedTeamAdmin logs in a TeamAdmin delegated to the given team and returns its
// session cookie + CSRF token.
func seedTeamAdmin(t *testing.T, e *rbacEnv, sub, team string) (cookie, csrf string) {
	t.Helper()
	ctx := context.Background()
	cookie, csrf = e.loginAs(t, sub, sub+"@corp.test")
	if err := e.admins.SetAdminRole(ctx, sub, RoleTeamAdmin); err != nil {
		t.Fatalf("set role: %v", err)
	}
	if err := e.admins.SetAdminTeams(ctx, sub, []string{team}); err != nil {
		t.Fatalf("set teams: %v", err)
	}
	return cookie, csrf
}

// TestCanTarget_OffboardTeamScope proves device offboard (POST /v1/devs/{id}/revoke)
// is team-scoped: a TeamAdmin may offboard its own team's device (2xx) but not a
// foreign team's (403). Owner (fleet scope) reaches any device. This also pins the
// reachability fix — under the prior Owner-only CapManageAdmins gate a TeamAdmin
// was refused at the capability gate and the CanTarget branch was dead.
func TestCanTarget_OffboardTeamScope(t *testing.T) {
	e := newRBACEnv(t)
	ctx := context.Background()

	for _, d := range []struct{ id, team string }{{"dev-red", "red"}, {"dev-blue", "blue"}} {
		if _, err := e.srv.store.CreateDev(ctx, store.Dev{DevID: d.id, TeamID: d.team, Status: "active"}); err != nil {
			t.Fatalf("create %s: %v", d.id, err)
		}
	}

	cookie, csrf := seedTeamAdmin(t, e, "ta-red", "red")

	// Own team → allowed (revoke returns 200 with a summary).
	if rr := e.do("POST", "/v1/devs/dev-red/revoke", cookie, csrf, ""); rr.Code != http.StatusOK {
		t.Fatalf("own-team offboard: status=%d want 200 body=%s", rr.Code, rr.Body.String())
	}
	// Foreign team → refused past the capability gate (403), not a data error.
	if rr := e.do("POST", "/v1/devs/dev-blue/revoke", cookie, csrf, ""); rr.Code != http.StatusForbidden {
		t.Fatalf("foreign-team offboard: status=%d want 403 body=%s", rr.Code, rr.Body.String())
	}

	// An Owner (fleet scope) reaches the foreign device — offboard is no longer
	// Owner-only-by-accident, it is fleet-reachable for org roles AND team-scoped
	// for delegated ones.
	oCookie, oCSRF := e.loginAs(t, "owner-x", "owner-x@corp.test")
	if err := e.admins.SetAdminRole(ctx, "owner-x", RoleOwner); err != nil {
		t.Fatalf("owner role: %v", err)
	}
	if rr := e.do("POST", "/v1/devs/dev-blue/revoke", oCookie, oCSRF, ""); rr.Code != http.StatusOK {
		t.Fatalf("owner offboard foreign dev: status=%d want 200 body=%s", rr.Code, rr.Body.String())
	}
}

// TestCanTarget_AssignmentTeamScope proves single-dev config assignment
// (POST /v1/assignments, target "dev:<id>") is team-scoped: binding a config to a
// device is a target-naming config-write, so a TeamAdmin may assign only within a
// team it administers. The fleet-wide "*" path stays the four-eyes op regardless of
// team membership (VAL-RBAC-003 precedence preserved).
func TestCanTarget_AssignmentTeamScope(t *testing.T) {
	e := newRBACEnv(t)
	ctx := context.Background()

	// A saved config rev to assign.
	rev, _, err := e.srv.store.SaveConfig(ctx, "cfg-a", []byte(`{"k":1}`), "seed")
	if err != nil {
		t.Fatalf("save config: %v", err)
	}
	for _, d := range []struct{ id, team string }{{"dev-red", "red"}, {"dev-blue", "blue"}} {
		if _, err := e.srv.store.CreateDev(ctx, store.Dev{DevID: d.id, TeamID: d.team, Status: "active"}); err != nil {
			t.Fatalf("create %s: %v", d.id, err)
		}
	}

	cookie, csrf := seedTeamAdmin(t, e, "ta-red", "red")

	body := func(dev string) string {
		b, _ := json.Marshal(map[string]any{
			"target": "dev:" + dev, "config_id": rev.ConfigID, "rev": rev.Rev,
		})
		return string(b)
	}

	// Own team → assignment created (201).
	if rr := e.do("POST", "/v1/assignments", cookie, csrf, body("dev-red")); rr.Code != http.StatusCreated {
		t.Fatalf("own-team assign: status=%d want 201 body=%s", rr.Code, rr.Body.String())
	}
	// Foreign team → refused past the capability gate (403).
	if rr := e.do("POST", "/v1/assignments", cookie, csrf, body("dev-blue")); rr.Code != http.StatusForbidden {
		t.Fatalf("foreign-team assign: status=%d want 403 body=%s", rr.Code, rr.Body.String())
	}
	// Fleet-wide "*" → still the four-eyes pending op (202), never immediate,
	// regardless of team membership (VAL-RBAC-003 precedence). Its target-scope check
	// is by design UNREACHABLE for a team-scoped principal — the "*" branch is
	// evaluated first.
	fleet, _ := json.Marshal(map[string]any{"target": "*", "config_id": rev.ConfigID, "rev": rev.Rev})
	if rr := e.do("POST", "/v1/assignments", cookie, csrf, string(fleet)); rr.Code != http.StatusAccepted {
		t.Fatalf("fleet assign by team-admin: status=%d want 202 (four-eyes) body=%s", rr.Code, rr.Body.String())
	}
}

// TestCanTarget_ConfigCRUDIsOrgGlobal documents (with a live assertion) WHY the
// config-rev CRUD surface stays on the plain Can capability check rather than
// CanTarget: a config rev is org-global, content-addressed policy content — it
// names NO device or team target, so there is nothing for CanTarget to scope
// against. A TeamAdmin therefore creates and deletes revs org-wide with only
// CapConfigWrite (the team-scoped decision lives at ASSIGN time, proven above).
// This is the honest read of VAL-CANTARGET-EVERYWHERE-001 for a targetless
// mutation, not a force-fit of CanTarget onto an org-global write.
func TestCanTarget_ConfigCRUDIsOrgGlobal(t *testing.T) {
	e := newRBACEnv(t)
	ctx := context.Background()

	// A device exists in team "red"; the TeamAdmin below administers only "red".
	if _, err := e.srv.store.CreateDev(ctx, store.Dev{DevID: "dev-red", TeamID: "red", Status: "active"}); err != nil {
		t.Fatalf("create dev: %v", err)
	}
	cookie, csrf := seedTeamAdmin(t, e, "ta-red", "red")

	// Create a config rev — accepted (201/200) with no target in play. A minimal
	// valid policy so the create backstop parses it.
	create := `{"name":"team-draft","policy":{"version":2,"tools":[{"id":"plan-arbitrage","state":"required"}]}}`
	rr := e.do("POST", "/v1/configs", cookie, csrf, create)
	if rr.Code != http.StatusCreated && rr.Code != http.StatusOK {
		t.Fatalf("org-global config create by team-admin: status=%d want 200/201 body=%s", rr.Code, rr.Body.String())
	}
	var out struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &out); err != nil || out.ID == "" {
		t.Fatalf("config create body: err=%v body=%s", err, rr.Body.String())
	}
	// Delete the same rev — also org-global, no target, so the TeamAdmin succeeds
	// (204). If CanTarget were (wrongly) force-fit here, this would 403 despite no
	// device/team being named.
	if dr := e.do("DELETE", "/v1/configs/"+out.ID, cookie, csrf, ""); dr.Code != http.StatusNoContent {
		t.Fatalf("org-global config delete by team-admin: status=%d want 204 body=%s", dr.Code, dr.Body.String())
	}
}
