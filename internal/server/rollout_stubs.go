package server

import "net/http"

// New rollout routes (mission-003, VAL-ROLL-005 dry-run · VAL-ROLL-009 manual
// rollback). STUB FILE — created by W-FOUND so routes.go is sealed up front;
// W-ROLL is its sole owner and MAY move these handlers into rollout.go (it is
// that file's sole writer) — delete this file when it does. The additive
// pct/start_at fields ride the EXISTING POST /v1/rollouts body (rollout.go),
// no new route.
//
// ⚠️ Percent rings, tag:/seg: selectors, and anything else that can resolve to
// every device MUST route through the single s.fleetWideEffect gate
// (fleetwide.go) before applying (VAL-ROLL-010).
//
// Routes (registered in routes.go):
//   POST /v1/rollouts/preview        CapDeploy  dry-run blast radius — writes
//        NOTHING, so deliberately NOT CSRF/idempotency wrapped (the
//        configs-preview precedent; the exemption is stated per VAL-ROLL-005)
//   POST /v1/rollouts/{id}/rollback  CapDeploy  mutation (CSRF+idempotency
//        wrapped; reuses the engine's rollbackLocked machinery)

func (s *Server) handleRolloutPreview(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	notImplemented(w, r, "W-ROLL")
}

func (s *Server) handleRolloutRollback(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	notImplemented(w, r, "W-ROLL")
}
