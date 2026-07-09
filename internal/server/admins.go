package server

import (
	"errors"
	"net/http"
	"strings"
)

// Admin lifecycle API (revamp B2, closes A1 capability-gap#1). The AdminStore has
// always been able to promote/demote roles and bind delegated team scope
// (SetAdminRole/SetAdminTeams), but no route exposed it — so after bootstrap
// there was no way to grant a Viewer a role or assign teams. These handlers wire
// that surface. All are CapManageAdmins-gated (Owner in practice) and, as admin
// cookie-session mutations, are CSRF- + Idempotency-wrapped at the route.

// setRoleReq is the POST /v1/admins/{sub}/role body.
type setRoleReq struct {
	Role string `json:"role"`
}

// setTeamsReq is the PUT /v1/admins/{sub}/teams body. "*" grants fleet scope; an
// empty list confines a delegated role to nothing (fails closed on CanTarget).
type setTeamsReq struct {
	Teams []string `json:"teams"`
}

// handleListAdmins answers GET /v1/admins — the org principal roster (sub, email,
// role, teams) the admin-management UI renders. Requires CapManageAdmins.
func (s *Server) handleListAdmins(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapManageAdmins); !ok {
		return
	}
	if s.admins == nil {
		writeError(w, r, http.StatusServiceUnavailable, "admin store not configured")
		return
	}
	admins, err := s.admins.Admins(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "admin list failed")
		return
	}
	off, lim := pageParams(r)
	page, next := pageSlice(admins, off, lim)
	if page == nil {
		page = []Admin{}
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"admins": page, "next_cursor": next})
}

// handleSetAdminRole answers POST /v1/admins/{sub}/role — elevate/demote an admin
// (explicit privilege grant, VAL-RBAC-002's counterpart). Requires CapManageAdmins.
// It refuses an unknown role (400) and refuses demoting the LAST Owner (409) so the
// org can never be locked out of admin management.
func (s *Server) handleSetAdminRole(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapManageAdmins)
	if !ok {
		return
	}
	if s.admins == nil {
		writeError(w, r, http.StatusServiceUnavailable, "admin store not configured")
		return
	}
	sub := r.PathValue("sub")
	var req setRoleReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid role request: "+err.Error())
		return
	}
	role := Role(req.Role)
	if _, known := roleCaps[role]; !known {
		writeError(w, r, http.StatusBadRequest, "unknown role")
		return
	}
	cur, err := s.admins.Admin(r.Context(), sub)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "unknown admin")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "admin lookup failed")
		return
	}
	// Lockout guard: never demote the last Owner — that would strip the org of the
	// only principal able to manage admins.
	if cur.Role == RoleOwner && role != RoleOwner {
		admins, err := s.admins.Admins(r.Context())
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "admin list failed")
			return
		}
		owners := 0
		for _, a := range admins {
			if a.Role == RoleOwner {
				owners++
			}
		}
		if owners <= 1 {
			writeError(w, r, http.StatusConflict, "cannot demote the last owner")
			return
		}
	}
	if err := s.admins.SetAdminRole(r.Context(), sub, role); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "unknown admin")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "role update failed")
		return
	}
	s.audit(r, p.Sub, p.Role, "admin.role.set", sub, "role="+string(role))
	writeJSON(w, r, http.StatusOK, map[string]any{"sub": sub, "role": role})
}

// handleSetAdminTeams answers PUT /v1/admins/{sub}/teams — bind the delegated team
// scope a team-scoped role (TeamAdmin/Approver) may act within (GAP-005). Requires
// CapManageAdmins. Org-level roles (Owner/Admin) ignore teams (fleet scope), but
// the binding is still stored for when the principal is later demoted.
func (s *Server) handleSetAdminTeams(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapManageAdmins)
	if !ok {
		return
	}
	if s.admins == nil {
		writeError(w, r, http.StatusServiceUnavailable, "admin store not configured")
		return
	}
	sub := r.PathValue("sub")
	var req setTeamsReq
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid teams request: "+err.Error())
		return
	}
	if err := s.admins.SetAdminTeams(r.Context(), sub, req.Teams); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "unknown admin")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "teams update failed")
		return
	}
	s.audit(r, p.Sub, p.Role, "admin.teams.set", sub, "teams="+strings.Join(req.Teams, ","))
	writeJSON(w, r, http.StatusOK, map[string]any{"sub": sub, "teams": req.Teams})
}
