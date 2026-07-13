package server

import (
	"context"
	"errors"
	"net/http"

	"tokenomics/internal/store"
)

// Requester-cancel of a pending four-eyes approval (mission-003, VAL-CANCEL-001).
// The Trust hub promised "requester-cancel lands in a later wave"
// (web2 approvals.tsx) — this is that wave.
//
//   POST /v1/approvals/{id}/cancel   CapReadFleet + in-handler requester gate
//
// This is a WITHDRAW, never an apply: cancel can only take a request the caller
// themselves opened OUT of the pending queue. It is NOT a four-eyes bypass — it
// never co-signs and never runs the underlying op (store.CancelApproval flips
// state to "cancelled" and returns; it never touches applyOpLocked). Only the
// original requester (approved_by == me.sub) may cancel; a non-requester gets 403,
// and an already-resolved/cancelled or expired approval gives an honest 4xx, not a
// silent no-op. Wrapped withCSRF(withIdempotency(...)) at the route.

// approvalCanceller is the optional store seam the cancel handler needs. It is a
// type assertion (NOT a Store-interface addition) so a backend without a cancel
// path keeps compiling — the same seam pattern retention.go uses for SetMaxAge.
// Memory implements it (store/orgsettings.go).
type approvalCanceller interface {
	CancelApproval(ctx context.Context, id, requester string) (store.Approval, error)
}

// handleCancelApproval answers POST /v1/approvals/{id}/cancel. Requires
// CapReadFleet (every admin role holds it); the real gate is ownership — only the
// approval's original requester may cancel. A non-requester is refused 403 and an
// already-resolved/expired approval a stable 4xx (VAL-CANCEL-001).
func (s *Server) handleCancelApproval(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapReadFleet)
	if !ok {
		return
	}
	canceller, ok := s.store.(approvalCanceller)
	if !ok {
		writeError(w, r, http.StatusNotImplemented, "approval cancel not supported by this store")
		return
	}
	id := r.PathValue("id")
	appr, err := canceller.CancelApproval(r.Context(), id, p.Sub)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "approval not found")
		return
	case errors.Is(err, store.ErrNotRequester):
		// A non-requester has no standing to withdraw someone else's approval; this is
		// distinct from the four-eyes co-sign, which a DISTINCT approver performs.
		writeError(w, r, http.StatusForbidden, "only the requester may cancel this approval")
		return
	case errors.Is(err, store.ErrAlreadyResolved):
		writeError(w, r, http.StatusConflict, "approval already resolved or cancelled")
		return
	case errors.Is(err, store.ErrApprovalExpired):
		writeError(w, r, http.StatusConflict, "approval expired; nothing to cancel")
		return
	case err != nil:
		writeError(w, r, http.StatusInternalServerError, "cancel failed")
		return
	}
	// Audited like any other approval-state transition (the requester withdrew it).
	s.audit(r, p.Sub, p.Role, "approval.cancel", appr.ID, "kind="+appr.Kind)
	writeJSON(w, r, http.StatusOK, map[string]any{"cancelled": true, "approval": appr})
}
