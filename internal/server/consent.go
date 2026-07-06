package server

import (
	"net/http"

	"tokenomics/internal/consent"
)

// consentRequest is the POST /v1/consent body. Action is "grant" or "revoke";
// Scope is one of the five consent tiers. DevID is required on the admin plane
// (whose target device is explicit) and ignored on the agent plane (which always
// acts on the caller's own dev id).
type consentRequest struct {
	DevID  string `json:"dev_id,omitempty"`
	Scope  string `json:"scope"`
	Action string `json:"action"` // grant | revoke
}

// handleConsent serves POST /v1/consent with two DISJOINT planes (DESIGN §3/§9,
// ADR-S10, P18):
//
//   - Admin plane (OIDC/admin session): an admin may ONLY revoke a scope — a
//     forced opt-out. An admin `grant`-on-behalf is structurally refused (403):
//     granting is a dev-only act (CONSENT-007).
//   - Agent plane (mTLS dev identity): the device self-services its OWN consent —
//     it may grant or revoke any scope for itself. This is the dev-side grant flow
//     that an admin cannot perform.
//
// A revoke on either plane runs the two-phase purge and returns the
// purge_completed_at proof (CONSENT-004/005/006).
func (s *Server) handleConsent(w http.ResponseWriter, r *http.Request) {
	var req consentRequest
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid consent request: "+err.Error())
		return
	}
	if !consent.KnownScope(req.Scope) {
		writeError(w, r, http.StatusBadRequest, "unknown consent scope")
		return
	}
	if req.Action != "grant" && req.Action != "revoke" {
		writeError(w, r, http.StatusBadRequest, "action must be grant or revoke")
		return
	}

	// ---- Admin plane: revoke-only (never grant-on-behalf) ------------------
	if p := s.principal(r); p.Authenticated {
		if !p.Can(CapManageConsent) {
			writeError(w, r, http.StatusForbidden, "insufficient capability")
			return
		}
		if req.Action != "revoke" {
			// Granting on a dev's behalf is impossible by construction (CONSENT-007).
			writeError(w, r, http.StatusForbidden, "an admin may only revoke consent; granting is dev-only")
			return
		}
		if req.DevID == "" {
			writeError(w, r, http.StatusBadRequest, "dev_id is required for an admin revoke")
			return
		}
		proof, err := s.store.RevokeConsent(r.Context(), req.DevID, req.Scope, "admin:"+p.Sub)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "revoke failed")
			return
		}
		// Heatboard propagation (VAL-FLEET-013): the tile flips to its consent
		// off-state and the aggregate drops the dev's weighting.
		s.PublishDevPatch(r.Context(), req.DevID)
		s.PublishFleetSummaryEvent(r.Context())
		writeJSON(w, r, http.StatusOK, map[string]any{
			"dev_id": req.DevID, "scope": req.Scope, "action": "revoke",
			"purge_completed_at": proof,
		})
		return
	}

	// ---- Agent plane: dev self-service (grant or revoke own scope) ---------
	devID, ok := s.agentID.DevID(r)
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "consent requires an admin session or a device mTLS identity")
		return
	}
	switch req.Action {
	case "grant":
		if err := s.store.GrantConsent(r.Context(), devID, req.Scope); err != nil {
			writeError(w, r, http.StatusInternalServerError, "grant failed")
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{
			"dev_id": devID, "scope": req.Scope, "action": "grant", "granted": true,
		})
	case "revoke":
		proof, err := s.store.RevokeConsent(r.Context(), devID, req.Scope, "dev:"+devID)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "revoke failed")
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{
			"dev_id": devID, "scope": req.Scope, "action": "revoke",
			"purge_completed_at": proof,
		})
	}
}
