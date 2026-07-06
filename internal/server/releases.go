package server

import (
	"encoding/base64"
	"errors"
	"net/http"

	"tokenomics/internal/store"
)

// handleRelease answers GET /v1/releases/{v} with a ROOT-signed release POINTER:
// the sha256, the ROOT-ed25519 signature, and the ring — as both response headers
// and a JSON body (VAL-SRV-013). The signature is produced by the air-gapped ROOT
// key, so a server holding only the online sub-key cannot forge it.
//
// The actual download → verify → atomic-swap → self-test → rollback self-update
// mechanism is the ADJACENT SC-track SEAM-SIGNING and is deliberately NOT built
// here — spine provides only the signed pointer (§C update-distribution,
// DEFER-P5 D-1, P26). The seam is a named ADR + injection point, not speculative
// code.
func (s *Server) handleRelease(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadReleases); !ok {
		return
	}
	version := r.PathValue("v")
	rel, err := s.store.Release(r.Context(), version)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "release not found")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "release lookup failed")
		return
	}
	sigB64 := base64.StdEncoding.EncodeToString(rel.Sig)
	w.Header().Set("X-Release-SHA256", rel.SHA256)
	w.Header().Set("X-Release-Sig", sigB64)
	w.Header().Set("X-Release-Ring", rel.Ring)
	writeJSON(w, r, http.StatusOK, map[string]any{
		"version": rel.Version,
		"sha256":  rel.SHA256,
		"sig":     sigB64,
		"ring":    rel.Ring,
	})
}
