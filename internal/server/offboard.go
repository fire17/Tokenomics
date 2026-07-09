package server

// Device offboarding (RES-FRIEND item 5, VAL-FRIEND-015/016): revoking a dev
// denylists every cert serial it was ever issued — the mTLS ingress then
// refuses the cert per handshake (denylistVerifier) AND per request
// (requireAgent), closing renew too (ADR-S7) — and centrally purges every
// friend edge and blocks row incident to the dev, so no peer's authoritative
// edge read still shows it and no stale block keeps silently dropping
// messages after either party has left. It follows the enrollment-token admin
// slice pattern (routes.go): capability-gated in-handler; the browser mutation is
// CSRF- + Idempotency-wrapped at the route (a cookie-session offboard needs a
// matching CSRF token, closing the cross-site forced-offboard vector).

import (
	"errors"
	"net/http"

	"tokenomics/internal/store"
)

// revokeDevResponse summarizes one offboarding run. The operation is
// idempotent: re-revoking an already-offboarded dev succeeds and reports zero
// remaining purges.
type revokeDevResponse struct {
	DevID          string `json:"dev_id"`
	SerialsRevoked int    `json:"serials_revoked"`
	EdgesPurged    int    `json:"edges_purged"`
	BlocksPurged   int    `json:"blocks_purged"`
}

// handleRevokeDev implements POST /v1/devs/{id}/revoke.
//
// Offboarding is a scoped fleet-management op, so it is gated by CapDeploy rather
// than the Owner-only CapManageAdmins (VAL-CANTARGET-EVERYWHERE-001). CapDeploy is
// held by exactly {Owner, Admin, TeamAdmin} — the intended offboarders — and is the
// capability CanTarget's team-target ("team:<id>") scoping is built around, so the
// team-confinement below is reachable: an org-level Owner/Admin has fleet scope and
// passes, a delegated TeamAdmin may offboard only its own team's devs. (Under the
// prior CapManageAdmins gate the CanTarget branch was dead — CapManageAdmins is
// Owner-only and an Owner always has fleet scope — and even a full Admin could not
// offboard at all, contradicting the "Owner/Admin pass through" intent.) The
// read-only Auditor/Viewer and the Approver lack CapDeploy and stay refused.
func (s *Server) handleRevokeDev(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	devID := r.PathValue("id")
	dev, err := s.store.Dev(r.Context(), devID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "unknown dev")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "dev lookup failed")
		return
	}
	// Team-scoping (GAP-005): confine a delegated principal to devs in a team it
	// administers. Owner/Admin (fleet scope) pass through; a team-scoped principal
	// may offboard only its own team's devs.
	if !p.CanTarget(CapDeploy, devTeamTarget(dev)) {
		writeError(w, r, http.StatusForbidden, "dev outside your team scope")
		return
	}

	// Denylist FIRST so the dev's transport access is closed before the purge —
	// no window where a still-connected agent can re-write a just-purged edge.
	serials, err := s.store.DevCertSerials(r.Context(), devID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "cert lookup failed")
		return
	}
	for _, serial := range serials {
		if err := s.store.DenylistCert(r.Context(), serial); err != nil && !errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusInternalServerError, "cert revocation failed")
			return
		}
	}
	edges, blocks, err := s.store.PurgeDevRelations(r.Context(), devID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "relation purge failed")
		return
	}
	if err := s.store.SetDevStatus(r.Context(), devID, "revoked"); err != nil {
		writeError(w, r, http.StatusInternalServerError, "status update failed")
		return
	}
	// Heatboard propagation (VAL-FLEET-011): flip the tile to its revoked state
	// and re-broadcast the summary — the aggregate excludes the dev from here on.
	s.PublishFleetEvent(r.Context(), EventDevRevoked, map[string]any{"dev_id": devID})
	s.PublishFleetSummaryEvent(r.Context())
	s.log.Info("dev revoked", "dev", devID,
		"serials_revoked", len(serials), "edges_purged", edges, "blocks_purged", blocks)
	writeJSON(w, r, http.StatusOK, revokeDevResponse{
		DevID: devID, SerialsRevoked: len(serials), EdgesPurged: edges, BlocksPurged: blocks,
	})
}
