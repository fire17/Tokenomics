package server

import "net/http"

// Tags / segments / bulk-action routes (mission-003, VAL-SEG-001..007). STUB
// FILE — created by W-FOUND; W-FLEET-SCOPE is its sole owner and fills every
// handler. Store substrate (Dev.Tags + SetDevTags, store.Segment CRUD with the
// closed SegmentMatch grammar) is already landed; this lane owns write-time
// predicate validation + per-org bounds (VAL-SEG-003), the /v1/fleet ?team=/
// ?tag=/?segment= server-side filters, the resolveTag/resolveSegment resolver
// funcs W-ROLL calls (VAL-SEG-005 boundary), and the per-device-authorized bulk
// routes (VAL-SEG-006).
//
// ⚠️ Bulk sets MUST route their resolved dev_id[] through the SINGLE
// s.fleetWideEffect gate (fleetwide.go) — a full-roster bulk set parks pending
// behind a distinct second approver (VAL-ROLL-010). Do not re-derive the rule.
//
// Routes (registered in routes.go; every mutation CSRF+idempotency wrapped):
//   PUT    /v1/devs/{id}/tags     CapDeploy        mutation (replace tag set)
//   GET    /v1/segments           CapReadFleet     (paged)
//   POST   /v1/segments           CapDeploy        mutation
//   GET    /v1/segments/{id}      CapReadFleet
//   PUT    /v1/segments/{id}      CapDeploy        mutation
//   DELETE /v1/segments/{id}      CapDeploy        mutation
//   POST   /v1/fleet/bulk/deploy  CapDeploy        mutation (dev_id[], per-device CanTarget)
//   POST   /v1/fleet/bulk/revoke  CapDeploy        mutation (dev_id[], per-device CanTarget)

func (s *Server) handleSetDevTags(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleListSegments(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleCreateSegment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleGetSegment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleUpdateSegment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleDeleteSegment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleBulkDeploy(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleBulkRevoke(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}
