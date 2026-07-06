package server

import "net/http"

// healthBody is the minimal liveness/readiness payload. It is deliberately
// content-free: no version, build id, dev identifiers, org data, secrets, or
// PII — nothing an unauthenticated caller could exploit (VAL-SRV-002, DESIGN
// §3/§17). Just a liveness marker and a readiness boolean.
type healthBody struct {
	Status string `json:"status"`
	Ready  bool   `json:"ready"`
}

// handleHealthz answers GET /v1/healthz with no authentication. It returns 200
// and the minimal body. Readiness is a boolean field (not a status code) so a
// probe distinguishes "process up" from "up but not serving" without any
// exploitable internal detail.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	ready := s.ready(r.Context())
	writeJSON(w, r, http.StatusOK, healthBody{Status: "ok", Ready: ready})
}
