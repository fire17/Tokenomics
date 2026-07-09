package server

import (
	"net/http"

	"tokenomics/internal/ca"
)

// AgentIdentifier resolves a dev-agent identity from a request. Agent transport
// authenticates with mTLS (the client cert CN is the dev id) — the counterpart to
// the admin OIDC Authenticator seam. It is the injection point for the
// spine-security mTLS stack; ok=false means no verified agent identity, and the
// agent routes (/v1/inbox, /v1/outbox, /v1/nudge) then return 401.
type AgentIdentifier interface {
	DevID(r *http.Request) (devID string, ok bool)
}

// AgentIDFunc adapts a function to AgentIdentifier.
type AgentIDFunc func(r *http.Request) (string, bool)

// DevID implements AgentIdentifier.
func (f AgentIDFunc) DevID(r *http.Request) (string, bool) { return f(r) }

// MTLSAgentID is the production agent identifier: it reads the dev id from the
// verified TLS client certificate's Subject CommonName. It requires a peer cert
// that the TLS layer already verified against the configured ClientCAs, so a
// forged or absent cert yields ok=false (→ 401). This is the mTLS path the
// VAL-PROTO evidence exercises.
var MTLSAgentID = AgentIDFunc(func(r *http.Request) (string, bool) {
	if r.TLS == nil || len(r.TLS.PeerCertificates) == 0 {
		return "", false
	}
	// Require a cert that actually VERIFIED against the configured ClientCAs
	// (VerifiedChains is only populated when the TLS layer chained the peer cert to
	// the mini-CA pool). A presented-but-unverified cert yields no identity → 401
	// (VAL-SEC-002). httptest servers using RequireAndVerifyClientCert also populate
	// this, so the transport tests keep passing.
	if len(r.TLS.VerifiedChains) == 0 {
		return "", false
	}
	leaf := r.TLS.PeerCertificates[0]
	// The dev_id is the URI SAN (tokenomics://dev/<id>), CommonName as fallback.
	if id := ca.DevIDFromCert(leaf); id != "" {
		return id, true
	}
	return "", false
})

// HeaderAgentID is the dev/test agent identifier (SEAM-AUTH stand-in): it reads
// the dev id from the X-Dev-ID header so an HTTP transcript can drive the agent
// routes without provisioning a client-cert PKI. It is enabled only behind the
// binary's --dev-auth flag; production wires MTLSAgentID. The transport decisions
// it feeds (seq, dedupe, retention) are the real ones.
var HeaderAgentID = AgentIDFunc(func(r *http.Request) (string, bool) {
	id := r.Header.Get("X-Dev-ID")
	if id == "" {
		return "", false
	}
	return id, true
})

// AnonAgentID identifies no agent — the safe default when no agent identifier is
// wired. Every agent route then returns 401.
var AnonAgentID = AgentIDFunc(func(r *http.Request) (string, bool) { return "", false })

// requireAgent resolves the agent dev id or writes 401 and returns ok=false. As
// defense-in-depth beyond the per-handshake denylist (VAL-SEC-003), it also
// re-checks the presented cert's serial against the store denylist per request —
// closing the window where a long-lived HTTP/2 connection established before
// revocation could otherwise keep serving on the reused connection.
func (s *Server) requireAgent(w http.ResponseWriter, r *http.Request) (string, bool) {
	devID, ok := s.agentID.DevID(r)
	if !ok {
		writeError(w, r, http.StatusUnauthorized, "agent authentication required (mTLS client cert)")
		return "", false
	}
	if r.TLS != nil && len(r.TLS.PeerCertificates) > 0 {
		leaf := r.TLS.PeerCertificates[0]
		serial := ca.SerialHex(leaf)
		deny, err := s.store.IsCertDenylisted(r.Context(), serial)
		if err != nil {
			// Fail-open on a store fault (availability over fleet lockout, matching
			// denylistVerifier) but never silently: a fault re-admits a revoked cert,
			// so surface the CN + error (VAL-SEC-003).
			s.log.WarnContext(r.Context(), "denylist lookup failed in requireAgent (fail-open)",
				"cn", leaf.Subject.CommonName, "serial", serial, "err", err)
		} else if deny {
			writeError(w, r, http.StatusForbidden, "certificate is revoked")
			return "", false
		}
	}
	// Heartbeat: every authenticated agent call refreshes LastSeen so fleet
	// staleness reflects reality, not just report cadence (B6). Best-effort —
	// a touch failure must never reject an otherwise-authenticated request.
	if err := s.store.TouchDev(r.Context(), devID); err != nil {
		s.log.WarnContext(r.Context(), "LastSeen touch failed", "dev", devID, "err", err)
	}
	return devID, true
}
