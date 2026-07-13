package server

import (
	"context"
	"crypto/ed25519"
	"net/http"
	"strconv"
	"strings"
	"time"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// devTeamTarget renders the CanTarget target string for a device — "team:<id>".
// A device with no team yields "team:", on which a team-scoped principal fails
// closed (only fleet-scope Owner/Admin/"*" may act) — the safe default for the
// CanTarget sweep (GAP-005).
func devTeamTarget(dev store.Dev) string { return "team:" + dev.TeamID }

// itoa / atoiDefault are the small int<->string helpers the four-eyes payload map
// (map[string]string) uses to carry the freeze ttl across the approval.
func itoa(n int) string { return strconv.Itoa(n) }

func atoiDefault(s string, def int) int {
	if n, err := strconv.Atoi(s); err == nil {
		return n
	}
	return def
}

// deployReq is the POST /v1/deploy body. AssignmentID is the MANUAL deploy
// trigger (VAL-DEPLOY-007): pressing Deploy fires the already-created assignment.
// Target "*" is the legacy fleet-wide rollout shape (the blast-radius op that
// requires four-eyes, VAL-RBAC-003); a concrete dev/team id is a scoped deploy a
// single capable principal may issue.
type deployReq struct {
	AssignmentID string `json:"assignment_id,omitempty"`
	Target       string `json:"target,omitempty"`
	Version      string `json:"version,omitempty"`
	Ring         string `json:"ring,omitempty"`
}

// handleDeploy answers POST /v1/deploy. It requires CapDeploy. The MANUAL deploy
// path fires an existing assignment by id: pressing Deploy is the only client
// trigger, and it records a deploy-history row (VAL-DEPLOY-007). A fleet-wide
// assignment that is still PENDING four-eyes approval is refused — it does not
// execute until approved (VAL-DEPLOY-003). The legacy target shape is preserved:
// a fleet-wide deploy (target="*") is queued as a four-eyes op (VAL-RBAC-003); a
// scoped deploy proceeds immediately.
func (s *Server) handleDeploy(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	var body deployReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if body.AssignmentID != "" {
		s.deployAssignment(w, r, p, body.AssignmentID)
		return
	}
	if body.Target == "" {
		writeError(w, r, http.StatusBadRequest, "assignment_id or target is required")
		return
	}
	if body.Target == "*" {
		appr, err := s.store.CreateApproval(r.Context(), store.Approval{
			Kind:       store.OpDeploy,
			Target:     "*",
			ApprovedBy: p.Sub,
			Payload:    map[string]string{"version": body.Version, "ring": body.Ring},
		})
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "approval create failed")
			return
		}
		writeJSON(w, r, http.StatusAccepted, map[string]any{
			"pending": true, "approval_id": appr.ID, "op": appr.Kind, "target": "*",
			"note": "fleet-wide deploy requires a distinct second approver (four-eyes)",
		})
		return
	}
	// Scoped deploy — a single capable principal proceeds, but only WITHIN its team
	// scope (GAP-005): an org-level Owner/Admin (or a "*"-team principal) may target
	// anything, while a delegated TeamAdmin/Approver may deploy only to a team it
	// administers ("team:<id>"). CanTarget re-checks CapDeploy and the team binding.
	if !p.CanTarget(CapDeploy, body.Target) {
		writeError(w, r, http.StatusForbidden, "deploy target outside your team scope")
		return
	}
	now := s.now()
	ring := deployRing(body)
	ro := &RolloutStatus{
		ID:        newRolloutID(),
		Rev:       body.Version,
		Target:    body.Target,
		Rings:     []*RingState{ring},
		CreatedBy: p.Sub,
		CreatedAt: now,
		UpdatedAt: now,
	}
	// Fleet-wide-EFFECT gate (VAL-ROLL-010, the single chokepoint in
	// fleetwide.go): a non-"*" target whose RESOLVED member set covers the whole
	// addressable fleet (e.g. team:<org-default> once every device auto-joins it)
	// is the same blast-radius op as "*" and parks pending behind a DISTINCT
	// second approver. The engine promotes it to ring0 on co-sign, exactly like a
	// literal "*" rollout.
	if s.fleetWideEffect(r.Context(), s.resolveMembers(r.Context(), ring.Selector)) {
		appr, err := s.store.CreateApproval(r.Context(), store.Approval{
			Kind:       store.OpDeploy,
			Target:     body.Target,
			ApprovedBy: p.Sub,
			Payload:    map[string]string{"version": body.Version, "ring": body.Ring, "target": body.Target},
		})
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "approval create failed")
			return
		}
		ro.State = RolloutPending
		ro.ApprovalID = appr.ID
		s.storeRollout(ro)
		writeJSON(w, r, http.StatusAccepted, map[string]any{
			"pending": true, "approval_id": appr.ID, "op": appr.Kind,
			"target": body.Target, "rollout_id": ro.ID,
			"note": fleetWideNote,
		})
		return
	}
	// A scoped deploy is a REAL rollout transition (VAL-DEPLOY-RING-001): the
	// staged-rollout engine enters ring0 immediately — recording a durable
	// Mode="rollout" DeployRecord tagged with the Ring name — and dwell +
	// auto-rollback advance it on scheduler ticks. Never a bare {"deployed":true}
	// with no recorded transition.
	s.storeRollout(ro)
	s.rolloutMu.Lock()
	s.startRollout(r.Context(), ro, now)
	view := s.rolloutView(ro)
	s.rolloutMu.Unlock()
	writeJSON(w, r, http.StatusOK, map[string]any{
		"deployed": true, "target": body.Target, "rollout_id": ro.ID, "rollout": view,
	})
}

// deployRing synthesizes the single ring a scoped POST /v1/deploy rolls through,
// named by the request's Ring field (default "ring0"). A bare device-id target is
// mapped to the "dev:<id>" selector grammar the engine resolves.
func deployRing(body deployReq) *RingState {
	name := body.Ring
	if name == "" {
		name = "ring0"
	}
	sel := body.Target
	if !strings.HasPrefix(sel, "team:") && !strings.HasPrefix(sel, "dev:") {
		sel = "dev:" + sel
	}
	return &RingState{
		Name:     name,
		Selector: sel,
		State:    ringPending,
		Dwell:    defaultDwell,
		Timeout:  defaultRingTimeout,
		Success:  defaultSuccessThreshold,
		Failure:  defaultFailureThreshold,
	}
}

// freezeReq is the POST /v1/freeze body: the emergency kill-switch parameters.
type freezeReq struct {
	TTLSeconds int    `json:"ttl_s"`
	Reason     string `json:"reason"`
}

// handleFreeze answers POST /v1/freeze — the emergency fleet kill-switch. It
// requires CapFreeze and is four-eyes-gated: a single principal cannot
// unilaterally halt the fleet (VAL-RBAC-004, ADR-S12). The call records the
// initiator's sign-off and QUEUES a pending approval; NO signed freeze blob is
// produced and NO freeze SSE event fires until a distinct second approver
// co-signs (in handleApprove → issueFreeze).
func (s *Server) handleFreeze(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapFreeze)
	if !ok {
		return
	}
	var body freezeReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	ttl := body.TTLSeconds
	if ttl <= 0 {
		ttl = 3600 // 1h default fail-safe window
	}
	appr, err := s.store.CreateApproval(r.Context(), store.Approval{
		Kind:       store.OpFreeze,
		Target:     "*",
		ApprovedBy: p.Sub,
		Payload:    map[string]string{"ttl_s": itoa(ttl), "reason": body.Reason},
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "approval create failed")
		return
	}
	writeJSON(w, r, http.StatusAccepted, map[string]any{
		"pending": true, "approval_id": appr.ID, "op": appr.Kind,
		"note": "fleet freeze requires a distinct second approver (four-eyes)",
	})
}

// freezePayload is the JSON body of the `freeze` SSE event broadcast to admin
// (/v1/fleet/events) and agent (/v1/nudge) streams on issuance (VAL-RBAC-004).
type freezePayload struct {
	ID     string `json:"id"`
	Active bool   `json:"active"`
	TTLS   int    `json:"ttl_s"`
	Reason string `json:"reason"`
}

// issueFreeze is the real producer of the freeze: it builds and (when a signer is
// configured) SIGNS a freeze blob, records it, and broadcasts a `freeze` SSE
// event carrying active/ttl_s/reason to every open admin fleet-events stream AND
// every agent nudge stream with a monotonic id. It is called only from the
// four-eyes co-sign path (handleApprove), so a single-approver attempt produces
// no blob and no event. It returns the signed blob for the co-sign response.
func (s *Server) issueFreeze(ctx context.Context, appr store.Approval) (wire.FreezeRef, freezePayload) {
	ttl := atoiDefault(appr.Payload["ttl_s"], 3600)
	reason := appr.Payload["reason"]
	blob := wire.FreezeRef{
		ID:           "freeze-" + appr.ID,
		TTLExpiresAt: s.now().Add(time.Duration(ttl) * time.Second).UTC(),
	}
	if s.freezeSigner != nil {
		blob.Sig = ed25519.Sign(s.freezeSigner, freezeSigningBytes(blob))
	}
	s.setFreeze(blob.TTLExpiresAt) // summary KPI source (VAL-FLEET-009)
	// Attach the signed freeze into every device's desired unit (re-signed) so a
	// polling/reconnecting `agent run` reads it and goes read-only — the durable
	// carrier behind the transient SSE broadcast (VAL-AGENT-RUN-001 freeze half).
	s.applyFreezeRef(ctx, blob)
	pl := freezePayload{ID: blob.ID, Active: true, TTLS: ttl, Reason: reason}
	// One bus publish fans the freeze to BOTH the admin fleet stream and every agent
	// nudge stream. No Audit flag: the four-eyes co-sign (POST approve) that reaches
	// here is already audited by the mutation middleware — a second row would double.
	s.bus.publish(ctx, Event{Kind: EventFreeze, Fleet: true, FleetName: EventFreeze, Payload: pl, NudgeBroadcast: true, NudgeName: EventFreeze})
	return blob, pl
}

// freezeSigningBytes is the canonical byte string the freeze Sig covers.
func freezeSigningBytes(f wire.FreezeRef) []byte {
	return []byte(f.ID + "|" + f.TTLExpiresAt.Format(time.RFC3339Nano))
}
