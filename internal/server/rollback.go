package server

import (
	"encoding/json"
	"net/http"

	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// rollbackReq is the POST /v1/configs/{id}/rollback body: the prior immutable rev
// to re-assign as the fleet's desired config.
type rollbackReq struct {
	Rev string `json:"rev"`
}

// handleRollback answers POST /v1/configs/{id}/rollback — a VERIFIED rollback
// (DESIGN §6, VAL-SIGN-004). Rollback re-assigns a prior IMMUTABLE config rev
// (a content hash): it makes that rev the org default and re-issues each affected
// device's DesiredState with a MONOTONICALLY BUMPED Version, re-signed by the
// online sub-key. There is no destructive edit and no data loss — the prior revs
// stay in the immutable chain — and the rollback is AUDITED (the hash-chained
// audit middleware records this mutation).
//
// It requires CapDeploy. The re-sign uses the online sub-key signer only; the
// air-gapped ROOT key is never involved (routine desired-state signing is sub-key
// work — ADR-S29, VAL-SIGN-003).
func (s *Server) handleRollback(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	configID := r.PathValue("id")
	var body rollbackReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if body.Rev == "" {
		writeError(w, r, http.StatusBadRequest, "rev is required")
		return
	}

	// The target rev must exist in the config's IMMUTABLE chain (rollback references
	// a prior content hash — it never fabricates one).
	cfg, err := s.store.Config(r.Context(), configID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "config not found")
		return
	}
	var target *store.ConfigRev
	for i := range cfg.Revs {
		if cfg.Revs[i].Rev == body.Rev {
			target = &cfg.Revs[i]
			break
		}
	}
	if target == nil {
		writeError(w, r, http.StatusNotFound, "config rev not found")
		return
	}

	// A rollback that re-signs desired units needs a real online sub-key. Fail
	// closed if the server has no signing identity (SIGN=1 no-op) rather than emit
	// an unsigned unit an agent would (correctly) reject (VAL-SIGN-003/004).
	if s.signer == nil || !s.signer.Configured() {
		writeError(w, r, http.StatusServiceUnavailable, "no signing identity configured (rollback cannot re-sign)")
		return
	}

	// Re-assign the prior rev as the org default (no destructive edit; the rev chain
	// is untouched).
	if err := s.store.SetOrgDefault(r.Context(), configID, body.Rev); err != nil {
		writeError(w, r, http.StatusInternalServerError, "org-default re-assign failed")
		return
	}

	// Re-issue every deployed device's DesiredState referencing the target rev, with
	// a monotonically-bumped Version, re-signed by the online sub-key.
	devs, err := s.store.Devs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "device enumeration failed")
		return
	}
	var pol wire.Policy
	if len(target.PolicyJSON) > 0 {
		if err := json.Unmarshal(target.PolicyJSON, &pol); err != nil {
			// Fail the rollback rather than re-deploy a zero-value policy: a corrupt
			// stored policy must never silently blank every device's config.
			writeError(w, r, http.StatusInternalServerError, "target revision policy is corrupt; rollback aborted")
			return
		}
	}
	reissued := 0
	for _, d := range devs {
		cur, _, err := s.store.Desired(r.Context(), d.DevID)
		if err != nil {
			continue // no unit deployed to this device → nothing to roll back
		}
		next := cur
		next.ConfigID = configID
		next.Rev = body.Rev
		next.Policy = pol
		next.Version = cur.Version + 1 // monotonic forward — never a downgrade
		next.Trust = nil               // routine unit carries no trust rotation
		if err := s.signer.SignDesired(&next); err != nil {
			writeError(w, r, http.StatusInternalServerError, "re-sign failed")
			return
		}
		if err := s.store.SetDesired(d.DevID, next); err != nil {
			writeError(w, r, http.StatusInternalServerError, "desired persist failed")
			return
		}
		if err := s.store.SetDesiredVersion(r.Context(), d.DevID, next.Version); err != nil {
			writeError(w, r, http.StatusInternalServerError, "version persist failed")
			return
		}
		reissued++
	}

	// The audit entry for this rollback is written by the audit middleware (actor =
	// p.Sub, action = POST .../rollback, target = the config path). We echo the
	// actor here for the transcript.
	writeJSON(w, r, http.StatusOK, map[string]any{
		"rolled_back_to": body.Rev,
		"config_id":      configID,
		"reissued":       reissued,
		"actor":          p.Sub,
	})
}
