package server

import "net/http"

// Levers-plan routes (mission-003, VAL-PLAN-001..006). STUB FILE — created by
// W-FOUND; W-PLAN is its sole owner and fills every handler. Store CRUD
// (store.Plan + Create/Plans/Plan/Update/DeletePlan, owner-scoped) is already
// landed; this lane owns the DTO shaping (camelCase createdAt in epoch-ms, the
// TS Plan interface), validation, and the plan→config COMPILE bridge
// (VAL-PLAN-005: deterministic content address, catalog identity pinned).
//
// Routes (registered in routes.go; every mutation CSRF+idempotency wrapped):
//   GET    /v1/plans               CapConfigWrite  (caller's plans only)
//   POST   /v1/plans               CapConfigWrite  mutation
//   GET    /v1/plans/{id}          CapConfigWrite  (owner-scoped; foreign id ⇒ 404)
//   PUT    /v1/plans/{id}          CapConfigWrite  mutation
//   DELETE /v1/plans/{id}          CapConfigWrite  mutation
//   POST   /v1/plans/{id}/compile  CapConfigWrite  mutation (writes a config rev)

// notImplemented is the shared 501 stub body for mission-003 scaffolded routes:
// the route is REGISTERED (so the surface, wrappers, and openapi row are landed
// by W-FOUND) but the feature lane has not filled the handler yet.
func notImplemented(w http.ResponseWriter, r *http.Request, lane string) {
	writeError(w, r, http.StatusNotImplemented, "not implemented yet ("+lane+")")
}

func (s *Server) handleListPlans(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapConfigWrite); !ok {
		return
	}
	notImplemented(w, r, "W-PLAN")
}

func (s *Server) handleCreatePlan(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapConfigWrite); !ok {
		return
	}
	notImplemented(w, r, "W-PLAN")
}

func (s *Server) handleGetPlan(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapConfigWrite); !ok {
		return
	}
	notImplemented(w, r, "W-PLAN")
}

func (s *Server) handleUpdatePlan(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapConfigWrite); !ok {
		return
	}
	notImplemented(w, r, "W-PLAN")
}

func (s *Server) handleDeletePlan(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapConfigWrite); !ok {
		return
	}
	notImplemented(w, r, "W-PLAN")
}

func (s *Server) handleCompilePlan(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapConfigWrite); !ok {
		return
	}
	notImplemented(w, r, "W-PLAN")
}
