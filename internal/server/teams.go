package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"tokenomics/internal/store"
)

// Team-entity routes (mission-003, VAL-TEAM-001..008). W-FLEET-SCOPE owns these
// handlers; the store CRUD (store.Team + the SetDevTeam missing-writer) is landed
// in internal/store/teams.go. This lane owns validation, paging
// (pageParams/next_cursor), the CanTarget no-self-escalation rule on device moves
// (VAL-TEAM-007), and the team-at-enroll effect (VAL-TEAM-006, in enroll.go).
//
// Routes (registered in routes.go; every mutation CSRF+idempotency wrapped):
//   GET    /v1/teams           CapReadFleet     (paged)
//   POST   /v1/teams           CapManageAdmins  mutation
//   GET    /v1/teams/{id}      CapReadFleet
//   PUT    /v1/teams/{id}      CapManageAdmins  mutation (rename)
//   DELETE /v1/teams/{id}      CapManageAdmins  mutation (honest unassign)
//   PUT    /v1/devs/{id}/team  CapDeploy        mutation (CanTarget in-handler)

// teamNameMaxLen bounds a team name so a chatty writer cannot store an unbounded
// blob (the same shape VAL-SEG-003 bounds tags/segments).
const teamNameMaxLen = 120

// teamBody is the create/rename request body.
type teamBody struct {
	Name string `json:"name"`
}

// teamView is the wire shape of a team (VAL-TEAM-001, the rbac_seam Team
// {ID,Name,Admins,DevIDs} shape). Membership is NOT denormalized on the stored
// Team — it is resolved from Dev.TeamID at read time (dev_ids), so a device move
// or a delete is reflected immediately and can never dangle.
type teamView struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Admins      []string `json:"admins,omitempty"`
	CreatedBy   string   `json:"created_by,omitempty"`
	CreatedAt   string   `json:"created_at"`
	DevIDs      []string `json:"dev_ids"`
	MemberCount int      `json:"member_count"`
}

// setDevTeamBody is the PUT /v1/devs/{id}/team request body. team_id "" unassigns.
type setDevTeamBody struct {
	TeamID string `json:"team_id"`
}

func (s *Server) handleListTeams(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	teams, err := s.store.Teams(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "team list failed")
		return
	}
	members := s.teamMembers(r.Context())
	views := make([]teamView, 0, len(teams))
	for _, t := range teams {
		views = append(views, teamToView(t, members[t.ID]))
	}
	off, lim := pageParams(r)
	page, next := pageSlice(views, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{"teams": page, "next_cursor": next})
}

func (s *Server) handleCreateTeam(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapManageAdmins)
	if !ok {
		return
	}
	var body teamBody
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, r, http.StatusBadRequest, "team name is required")
		return
	}
	if len(name) > teamNameMaxLen {
		writeError(w, r, http.StatusBadRequest, "team name too long")
		return
	}
	t, err := s.store.CreateTeam(r.Context(), name, p.Sub)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, r, http.StatusCreated, teamToView(t, nil))
}

func (s *Server) handleGetTeam(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	id := r.PathValue("id")
	t, err := s.store.Team(r.Context(), id)
	if err != nil {
		s.writeStoreError(w, r, err, "team not found")
		return
	}
	members := s.teamMembers(r.Context())
	writeJSON(w, r, http.StatusOK, teamToView(t, members[t.ID]))
}

func (s *Server) handleRenameTeam(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapManageAdmins); !ok {
		return
	}
	id := r.PathValue("id")
	var body teamBody
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, r, http.StatusBadRequest, "team name is required")
		return
	}
	if len(name) > teamNameMaxLen {
		writeError(w, r, http.StatusBadRequest, "team name too long")
		return
	}
	t, err := s.store.RenameTeam(r.Context(), id, name)
	if err != nil {
		s.writeStoreError(w, r, err, "team not found")
		return
	}
	members := s.teamMembers(r.Context())
	writeJSON(w, r, http.StatusOK, teamToView(t, members[id]))
}

func (s *Server) handleDeleteTeam(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapManageAdmins); !ok {
		return
	}
	id := r.PathValue("id")
	// The store DeleteTeam honestly UNASSIGNS member devices (clears Dev.TeamID) —
	// never deletes them and never leaves a dangling team id (VAL-TEAM-002). A live
	// rollout carrying "team:<id>" is not touched here: its selector then resolves
	// to an empty set and the engine fails that ring closed with a recorded reason
	// (W-ROLL's resolver), never crashing.
	if err := s.store.DeleteTeam(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "team not found")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "team delete failed")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// handleSetDevTeam is THE previously-missing Dev.TeamID production writer
// (VAL-TEAM-003): before this, only tests set a device's team, so every
// team-scoped principal failed closed. It is capability-gated (CapDeploy) and
// enforces the no-self-escalation rule (VAL-TEAM-007): a team-scoped admin may
// move a device only within its own scope, never grant itself a new device.
func (s *Server) handleSetDevTeam(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	devID := r.PathValue("id")
	var body setDevTeamBody
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	dev, err := s.store.Dev(r.Context(), devID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "device not found")
		return
	}
	newTeam := strings.TrimSpace(body.TeamID)
	// No-self-escalation (VAL-TEAM-007): a team-scoped principal must control BOTH
	// the device's CURRENT team (to move it OUT) AND the destination team (to move
	// it IN). Fleet-scope (Owner/Admin, or a "*" team) passes both by definition.
	// This is why reassigning teams is not a privilege-escalation path around
	// CanTarget: a delegated admin can never pull a foreign/unassigned device into
	// its own scope, nor push one of its devices into a team it does not administer.
	// Unassigning ("") is a de-escalation still gated by the source-scope check.
	if !p.CanTarget(CapDeploy, devTeamTarget(dev)) {
		writeError(w, r, http.StatusForbidden, "cannot move a device out of a team outside your scope")
		return
	}
	if newTeam != "" && !p.CanTarget(CapDeploy, "team:"+newTeam) {
		writeError(w, r, http.StatusForbidden, "cannot move a device into a team outside your scope")
		return
	}
	if err := s.store.SetDevTeam(r.Context(), devID, newTeam); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			// The device exists (checked above), so ErrNotFound here means the
			// destination team is unknown.
			writeError(w, r, http.StatusNotFound, "team not found")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "team assignment failed")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"dev_id": devID, "team_id": newTeam})
}

// teamMembers resolves team membership from the canonical Dev.TeamID column into
// teamID -> sorted []devID. One pass over the (already dev_id-sorted) fleet, so
// every team view reflects live membership without denormalizing it onto Team.
func (s *Server) teamMembers(ctx context.Context) map[string][]string {
	devs, err := s.store.Devs(ctx)
	if err != nil {
		return nil
	}
	m := map[string][]string{}
	for _, d := range devs {
		if d.TeamID != "" {
			m[d.TeamID] = append(m[d.TeamID], d.DevID)
		}
	}
	return m
}

// teamToView projects a stored Team plus its resolved membership onto the wire
// shape, always emitting a non-nil dev_ids for a stable client shape.
func teamToView(t store.Team, members []string) teamView {
	if members == nil {
		members = []string{}
	}
	return teamView{
		ID:          t.ID,
		Name:        t.Name,
		Admins:      t.Admins,
		CreatedBy:   t.CreatedBy,
		CreatedAt:   t.CreatedAt.UTC().Format(time.RFC3339),
		DevIDs:      members,
		MemberCount: len(members),
	}
}

// writeStoreError maps a store lookup error to 404 (not found) or 500, sharing the
// mapping across the team read handlers.
func (s *Server) writeStoreError(w http.ResponseWriter, r *http.Request, err error, notFoundMsg string) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, notFoundMsg)
		return
	}
	writeError(w, r, http.StatusInternalServerError, "store error")
}
