package server

import (
	"errors"
	"net/http"

	"tokenomics/internal/store"
)

// handleDesired answers GET /v1/desired — the agent's config-pull fast path
// (RES-7). It authenticates the calling agent (mTLS client-cert CN → dev id, the
// SEAM-AUTH seam) and serves that device's SIGNED DesiredState with a content
// ETag. When the client presents a matching If-None-Match it returns 304 Not
// Modified with an empty body — the no-change path an idle sync rides
// (VAL-DESIRED-001). The unit carries a valid SignedBy + Sig produced by the
// online sub-key at deploy; the server never re-signs on read, so this stays the
// <50ms p99 denormalized fast path (DESIGN §13).
func (s *Server) handleDesired(w http.ResponseWriter, r *http.Request) {
	devID, ok := s.requireAgent(w, r)
	if !ok {
		return
	}
	d, etag, err := s.store.Desired(r.Context(), devID)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "no desired state deployed for this device")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "desired lookup failed")
		return
	}
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, r, http.StatusOK, map[string]any{"desired": d, "etag": etag})
}

// handleTrust answers GET /v1/trust — the root-signed key-set as the offline
// sub-key-rotation fallback (ADR-S24). An agent that was offline across a sub-key
// rotation (and thus missed the in-band DesiredState.Trust) fetches the current
// root-signed TrustBundle here; because it is root-signed, an already-enrolled
// agent accepts the rotated sub-key without re-enrollment. ETag/304-gated like
// /v1/desired (VAL-DESIRED-008).
func (s *Server) handleTrust(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.requireAgent(w, r); !ok {
		return
	}
	tb, etag, err := s.store.Trust(r.Context())
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "no trust bundle configured")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "trust lookup failed")
		return
	}
	if match := r.Header.Get("If-None-Match"); match != "" && match == etag {
		w.Header().Set("ETag", etag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	writeJSON(w, r, http.StatusOK, map[string]any{"trust": tb, "etag": etag})
}
