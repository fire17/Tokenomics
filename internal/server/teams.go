package server

import "net/http"

// Team-entity routes (mission-003, VAL-TEAM-001..008). STUB FILE — created by
// W-FOUND; W-FLEET-SCOPE is its sole owner and fills every handler. Store CRUD
// (store.Team + the SetDevTeam missing-writer) is already landed; this lane
// owns validation, paging (pageParams/next_cursor), the CanTarget
// no-self-escalation rule on device moves (VAL-TEAM-007), and the
// team-at-enroll effect (VAL-TEAM-006, reading store.OrgSettings.Defaults.
// DefaultTeam via the accessor W-FOUND landed).
//
// Routes (registered in routes.go; every mutation CSRF+idempotency wrapped):
//   GET    /v1/teams           CapReadFleet     (paged)
//   POST   /v1/teams           CapManageAdmins  mutation
//   GET    /v1/teams/{id}      CapReadFleet
//   PUT    /v1/teams/{id}      CapManageAdmins  mutation (rename)
//   DELETE /v1/teams/{id}      CapManageAdmins  mutation (honest unassign)
//   PUT    /v1/devs/{id}/team  CapDeploy        mutation (CanTarget in-handler)

func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapManageAdmins); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleGetTeam(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleRenameTeam(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapManageAdmins); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapManageAdmins); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}

func (s *Server) handleSetDevTeam(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	notImplemented(w, r, "W-FLEET-SCOPE")
}
