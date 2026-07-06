package server_test

import (
	"net/http"
	"testing"
	"time"
)

// pickConfigRev returns a concrete (config_id, rev) from the seeded fixture via
// the real GET /v1/configs surface — the same source the SPA AssignWizard reads.
func (h *harness) pickConfigRev(t *testing.T) (string, string) {
	t.Helper()
	resp := h.req(t, "GET", "/v1/configs", "Admin", "alice", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /v1/configs = %d", resp.StatusCode)
	}
	var body struct {
		ConfigRevs []struct {
			ConfigID string `json:"config_id"`
			Rev      string `json:"rev"`
			Draft    bool   `json:"draft"`
		} `json:"config_revs"`
	}
	decodeBody(t, resp, &body)
	for _, cr := range body.ConfigRevs {
		if !cr.Draft && cr.ConfigID != "" && cr.Rev != "" {
			return cr.ConfigID, cr.Rev
		}
	}
	t.Fatalf("no non-draft config rev in fixture")
	return "", ""
}

// ---- VAL-DEPLOY-001: assign a configuration to a single dev ------------------

func TestAssignment_SingleDev(t *testing.T) {
	h := newHarness(t)
	cid, rev := h.pickConfigRev(t)
	body := mustJSON(map[string]any{
		"target": "dev:dev-alice", "config_id": cid, "rev": rev,
		"deploy": map[string]any{"mode": "manual"},
	})
	resp := h.req(t, "POST", "/v1/assignments", "Admin", "alice", body)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("single-dev assign = %d, want 201; body=%s", resp.StatusCode, readAll(t, resp))
	}
	var out struct {
		Assignment struct {
			ID     string `json:"id"`
			Target string `json:"target"`
			State  string `json:"state"`
		} `json:"assignment"`
	}
	decodeBody(t, resp, &out)
	if out.Assignment.Target != "dev:dev-alice" || out.Assignment.State != "active" {
		t.Fatalf("assignment = %+v, want target=dev:dev-alice state=active", out.Assignment)
	}
	// Reflected in the list.
	list := h.listAssignments(t)
	if !containsAssignment(list, out.Assignment.ID, "dev:dev-alice") {
		t.Fatalf("assignment %s not reflected in GET /v1/assignments: %+v", out.Assignment.ID, list)
	}
}

// ---- VAL-DEPLOY-002/003: assign to all devs → pending approval, no execute ----

func TestAssignment_FleetWide_PendingApproval_NoExecute(t *testing.T) {
	h := newHarness(t)
	cid, rev := h.pickConfigRev(t)
	body := mustJSON(map[string]any{
		"target": "*", "config_id": cid, "rev": rev,
		"deploy": map[string]any{"mode": "manual"},
	})
	resp := h.req(t, "POST", "/v1/assignments", "Admin", "alice", body)
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("fleet-wide assign = %d, want 202 pending; body=%s", resp.StatusCode, readAll(t, resp))
	}
	var out struct {
		Pending    bool   `json:"pending"`
		ApprovalID string `json:"approval_id"`
		Assignment struct {
			ID    string `json:"id"`
			State string `json:"state"`
		} `json:"assignment"`
	}
	decodeBody(t, resp, &out)
	if !out.Pending || out.ApprovalID == "" || out.Assignment.State != "pending" {
		t.Fatalf("want pending assignment behind an approval; got %+v", out)
	}

	// The pending queue renders the request with its requester + target (DEPLOY-005).
	appr := h.pendingApprovals(t)
	found := false
	for _, a := range appr {
		if a["id"] == out.ApprovalID {
			found = true
			if a["approved_by"] != "alice" || a["target"] != "*" {
				t.Fatalf("approval requester/target = %v, want alice/*", a)
			}
		}
	}
	if !found {
		t.Fatalf("approval %s not in pending queue: %+v", out.ApprovalID, appr)
	}

	// Manual deploy of the still-pending assignment MUST NOT execute (DEPLOY-003).
	dep := h.req(t, "POST", "/v1/deploy", "Admin", "alice",
		mustJSON(map[string]any{"assignment_id": out.Assignment.ID}))
	if dep.StatusCode != http.StatusConflict {
		t.Fatalf("deploy of pending assignment = %d, want 409 (blocked until approved); body=%s",
			dep.StatusCode, readAll(t, dep))
	}
	if hist := h.deployHistory(t); len(hist) != 0 {
		t.Fatalf("deploy history should be empty while pending, got %d rows", len(hist))
	}
}

// ---- VAL-DEPLOY-004: server forbids self-approval; distinct admin approves ----

func TestFourEyes_SelfApprovalRefused_DistinctApproves(t *testing.T) {
	h := newHarness(t)
	cid, rev := h.pickConfigRev(t)
	resp := h.req(t, "POST", "/v1/assignments", "Admin", "alice",
		mustJSON(map[string]any{
			"target": "*", "config_id": cid, "rev": rev,
			"deploy": map[string]any{"mode": "manual"},
		}))
	var out struct {
		ApprovalID string `json:"approval_id"`
		Assignment struct {
			ID string `json:"id"`
		} `json:"assignment"`
	}
	decodeBody(t, resp, &out)

	// The REQUESTER approving their own request is refused server-side (403).
	self := h.req(t, "POST", "/v1/approvals/"+out.ApprovalID+"/approve", "Admin", "alice", nil)
	if self.StatusCode != http.StatusForbidden {
		t.Fatalf("self-approval = %d, want 403; body=%s", self.StatusCode, readAll(t, self))
	}
	// Still pending; assignment still not active.
	if a := h.assignment(t, out.Assignment.ID); a["state"] != "pending" {
		t.Fatalf("assignment state after self-approval = %v, want still pending", a["state"])
	}

	// A DISTINCT admin approves → the assignment flips to active.
	ok := h.req(t, "POST", "/v1/approvals/"+out.ApprovalID+"/approve", "Admin", "bob", nil)
	if ok.StatusCode != http.StatusOK {
		t.Fatalf("distinct approve = %d, want 200; body=%s", ok.StatusCode, readAll(t, ok))
	}
	if a := h.assignment(t, out.Assignment.ID); a["state"] != "active" {
		t.Fatalf("assignment state after distinct approve = %v, want active", a["state"])
	}

	// Now a manual deploy of the approved assignment executes + records history.
	dep := h.req(t, "POST", "/v1/deploy", "Admin", "alice",
		mustJSON(map[string]any{"assignment_id": out.Assignment.ID}))
	if dep.StatusCode != http.StatusOK {
		t.Fatalf("deploy after approval = %d, want 200; body=%s", dep.StatusCode, readAll(t, dep))
	}
	if len(h.deployHistory(t)) != 1 {
		t.Fatalf("want 1 deploy-history row after approved deploy")
	}
}

// ---- VAL-DEPLOY-006: approve/reject transitions an approval's state ----------

func TestApproval_RejectTransition(t *testing.T) {
	h := newHarness(t)
	cid, rev := h.pickConfigRev(t)
	resp := h.req(t, "POST", "/v1/assignments", "Admin", "alice",
		mustJSON(map[string]any{
			"target": "*", "config_id": cid, "rev": rev,
			"deploy": map[string]any{"mode": "manual"},
		}))
	var out struct {
		ApprovalID string              `json:"approval_id"`
		Assignment struct{ ID string } `json:"assignment"`
	}
	decodeBody(t, resp, &out)
	rej := h.req(t, "POST", "/v1/approvals/"+out.ApprovalID+"/reject", "Admin", "bob", nil)
	if rej.StatusCode != http.StatusOK {
		t.Fatalf("reject = %d, want 200", rej.StatusCode)
	}
	var ra map[string]any
	decodeBody(t, rej, &ra)
	if ra["state"] != "rejected" {
		t.Fatalf("approval state = %v, want rejected", ra["state"])
	}
	// No longer in the pending queue.
	for _, a := range h.pendingApprovals(t) {
		if a["id"] == out.ApprovalID {
			t.Fatalf("rejected approval still pending")
		}
	}
}

// ---- VAL-DEPLOY-007: manual deploy fires via POST /v1/deploy {assignment_id} --
// and records a deploy-history row + an audit entry.

func TestManualDeploy_HistoryAndAudit(t *testing.T) {
	h := newHarness(t)
	cid, rev := h.pickConfigRev(t)
	resp := h.req(t, "POST", "/v1/assignments", "Admin", "alice",
		mustJSON(map[string]any{
			"target": "dev:dev-bob", "config_id": cid, "rev": rev,
			"deploy": map[string]any{"mode": "manual"},
		}))
	var out struct {
		Assignment struct{ ID string } `json:"assignment"`
	}
	decodeBody(t, resp, &out)

	dep := h.req(t, "POST", "/v1/deploy", "Admin", "alice",
		mustJSON(map[string]any{"assignment_id": out.Assignment.ID}))
	if dep.StatusCode != http.StatusOK {
		t.Fatalf("manual deploy = %d, want 200; body=%s", dep.StatusCode, readAll(t, dep))
	}
	var dr map[string]any
	decodeBody(t, dep, &dr)
	if dr["deployed"] != true || dr["assignment_id"] != out.Assignment.ID {
		t.Fatalf("deploy resp = %+v", dr)
	}

	hist := h.deployHistory(t)
	if len(hist) != 1 || hist[0]["mode"] != "manual" || hist[0]["target"] != "dev:dev-bob" {
		t.Fatalf("deploy history = %+v, want 1 manual dev-bob row", hist)
	}

	// The audit log carries an entry for the deploy mutation (audit entry per deploy).
	if !h.auditHasAction(t, "POST /v1/deploy") {
		t.Fatalf("no audit entry for POST /v1/deploy")
	}
}

// ---- VAL-DEPLOY-009: periodic assignment renders next_deploy_at + cadence -----

func TestPeriodicAssignment_NextDeployAt(t *testing.T) {
	h := newHarness(t)
	cid, rev := h.pickConfigRev(t)
	before := time.Now()
	resp := h.req(t, "POST", "/v1/assignments", "Admin", "alice",
		mustJSON(map[string]any{
			"target": "dev:dev-alice", "config_id": cid, "rev": rev,
			"deploy": map[string]any{"mode": "periodic", "cadence": map[string]any{"every": "24h"}},
		}))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("periodic assign = %d, want 201; body=%s", resp.StatusCode, readAll(t, resp))
	}
	var out struct {
		Assignment struct {
			ID           string `json:"id"`
			NextDeployAt string `json:"next_deploy_at"`
			Deploy       struct {
				Mode    string `json:"mode"`
				Cadence struct {
					Every string `json:"every"`
				} `json:"cadence"`
			} `json:"deploy"`
		} `json:"assignment"`
	}
	decodeBody(t, resp, &out)
	if out.Assignment.Deploy.Mode != "periodic" || out.Assignment.Deploy.Cadence.Every != "24h" {
		t.Fatalf("cadence not echoed: %+v", out.Assignment.Deploy)
	}
	if out.Assignment.NextDeployAt == "" {
		t.Fatalf("periodic assignment missing next_deploy_at")
	}
	nda, err := time.Parse(time.RFC3339, out.Assignment.NextDeployAt)
	if err != nil {
		t.Fatalf("next_deploy_at not RFC3339: %v", err)
	}
	// ~ now + 24h.
	want := before.Add(24 * time.Hour)
	if diff := nda.Sub(want); diff < -2*time.Minute || diff > 2*time.Minute {
		t.Fatalf("next_deploy_at = %v, want ~%v (now+24h)", nda, want)
	}
}

// ---- VAL-DEPLOY-010: deploy window is editable + echoed; invalid tz → 400 -----

func TestDeployWindow_EchoedAndValidated(t *testing.T) {
	h := newHarness(t)
	cid, rev := h.pickConfigRev(t)
	win := map[string]any{"days": []string{"mon", "wed", "fri"}, "start": "09:00", "end": "17:00", "tz": "America/New_York"}
	resp := h.req(t, "POST", "/v1/assignments", "Admin", "alice",
		mustJSON(map[string]any{
			"target": "dev:dev-alice", "config_id": cid, "rev": rev,
			"deploy": map[string]any{"mode": "periodic", "cadence": map[string]any{"every": "12h"}},
			"window": win,
		}))
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("windowed assign = %d, want 201; body=%s", resp.StatusCode, readAll(t, resp))
	}
	var out struct {
		Assignment struct {
			Window struct {
				Days  []string `json:"days"`
				Start string   `json:"start"`
				End   string   `json:"end"`
				TZ    string   `json:"tz"`
			} `json:"window"`
		} `json:"assignment"`
	}
	decodeBody(t, resp, &out)
	w := out.Assignment.Window
	if len(w.Days) != 3 || w.Start != "09:00" || w.End != "17:00" || w.TZ != "America/New_York" {
		t.Fatalf("window not echoed verbatim: %+v", w)
	}
	// An invalid timezone is rejected.
	bad := h.req(t, "POST", "/v1/assignments", "Admin", "alice",
		mustJSON(map[string]any{
			"target": "dev:dev-alice", "config_id": cid, "rev": rev,
			"deploy": map[string]any{"mode": "manual"},
			"window": map[string]any{"tz": "Mars/Phobos"},
		}))
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid tz window = %d, want 400", bad.StatusCode)
	}
}

// ---- capability gate: a viewer cannot assign or deploy ----------------------

func TestAssignment_ViewerForbidden(t *testing.T) {
	h := newHarness(t)
	cid, rev := h.pickConfigRev(t)
	resp := h.req(t, "POST", "/v1/assignments", "Viewer", "vic",
		mustJSON(map[string]any{
			"target": "dev:dev-alice", "config_id": cid, "rev": rev,
			"deploy": map[string]any{"mode": "manual"},
		}))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("viewer assign = %d, want 403", resp.StatusCode)
	}
}

// ---- VAL-DEPLOY-014/015: suggestion review queue + audited accept/reject ------

func TestSuggestions_ListAndAuditedAccept(t *testing.T) {
	h := newHarness(t)
	// The queue renders the seeded suggestion with its authored recommendation.
	resp := h.req(t, "GET", "/v1/suggestions?state=pending", "Admin", "alice", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /v1/suggestions = %d", resp.StatusCode)
	}
	var sl struct {
		Suggestions []struct {
			ID  string `json:"id"`
			Rec struct {
				Title       string `json:"title"`
				Description string `json:"description"`
			} `json:"rec"`
		} `json:"suggestions"`
	}
	decodeBody(t, resp, &sl)
	if len(sl.Suggestions) == 0 || sl.Suggestions[0].Rec.Title == "" {
		t.Fatalf("suggestion queue empty or missing authored rec: %+v", sl)
	}
	id := sl.Suggestions[0].ID
	acc := h.req(t, "POST", "/v1/suggestions/"+id+"/accept", "Admin", "alice", nil)
	if acc.StatusCode != http.StatusCreated {
		t.Fatalf("accept suggestion = %d, want 201; body=%s", acc.StatusCode, readAll(t, acc))
	}
	if !h.auditHasAction(t, "POST /v1/suggestions/"+id+"/accept") {
		t.Fatalf("no audit entry for suggestion accept")
	}
}

// ---- helpers ----------------------------------------------------------------

func (h *harness) listAssignments(t *testing.T) []map[string]any {
	t.Helper()
	resp := h.req(t, "GET", "/v1/assignments", "Admin", "alice", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /v1/assignments = %d", resp.StatusCode)
	}
	var b struct {
		Assignments []map[string]any `json:"assignments"`
	}
	decodeBody(t, resp, &b)
	return b.Assignments
}

func (h *harness) assignment(t *testing.T, id string) map[string]any {
	t.Helper()
	for _, a := range h.listAssignments(t) {
		if a["id"] == id {
			return a
		}
	}
	t.Fatalf("assignment %s not found", id)
	return nil
}

func (h *harness) pendingApprovals(t *testing.T) []map[string]any {
	t.Helper()
	resp := h.req(t, "GET", "/v1/approvals", "Admin", "alice", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /v1/approvals = %d", resp.StatusCode)
	}
	var b struct {
		Approvals []map[string]any `json:"approvals"`
	}
	decodeBody(t, resp, &b)
	return b.Approvals
}

func (h *harness) deployHistory(t *testing.T) []map[string]any {
	t.Helper()
	resp := h.req(t, "GET", "/v1/deploys", "Admin", "alice", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /v1/deploys = %d", resp.StatusCode)
	}
	var b struct {
		Deploys []map[string]any `json:"deploys"`
	}
	decodeBody(t, resp, &b)
	return b.Deploys
}

func (h *harness) auditHasAction(t *testing.T, action string) bool {
	t.Helper()
	resp := h.req(t, "GET", "/v1/audit", "Admin", "alice", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET /v1/audit = %d", resp.StatusCode)
	}
	var b struct {
		Audit []map[string]any `json:"audit"`
	}
	decodeBody(t, resp, &b)
	for _, e := range b.Audit {
		if e["action"] == action {
			return true
		}
	}
	return false
}

func containsAssignment(list []map[string]any, id, target string) bool {
	for _, a := range list {
		if a["id"] == id && a["target"] == target {
			return true
		}
	}
	return false
}
