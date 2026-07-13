package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"tokenomics/internal/store"
)

// ---- Assignments (§B assign a config to one/all devs) ------------------------

// assignReq is the POST /v1/assignments body. Target is "dev:<id>" for a single
// device or "*" for the whole fleet. Deploy carries the declarative schedule
// (manual/periodic + cadence); Window is the optional quiet-hours constraint.
type assignReq struct {
	Target string              `json:"target"`
	Config string              `json:"config_id"`
	Rev    string              `json:"rev"`
	Deploy store.DeploySpec    `json:"deploy"`
	Window *store.DeployWindow `json:"window,omitempty"`
}

// handleCreateAssignment answers POST /v1/assignments — bind a config rev to a
// deploy target (CapDeploy). A single-dev assignment ("dev:<id>") is created
// active and returns 201. A fleet-wide assignment ("*") is the blast-radius op:
// it is created PENDING behind a four-eyes approval and returns 202 — it does
// NOT execute until a distinct approver co-signs (VAL-DEPLOY-001/002/003). For a
// periodic assignment the server computes next_deploy_at up front (VAL-DEPLOY-009).
func (s *Server) handleCreateAssignment(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	var body assignReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if body.Target == "" {
		writeError(w, r, http.StatusBadRequest, "target is required (\"dev:<id>\" or \"*\")")
		return
	}
	if !validTarget(body.Target) {
		writeError(w, r, http.StatusBadRequest, "target must be \"*\" or \"dev:<id>\"")
		return
	}
	if body.Config == "" || body.Rev == "" {
		writeError(w, r, http.StatusBadRequest, "config_id and rev are required")
		return
	}
	// The (config,rev) must exist before we bind a deploy to it.
	cfg, err := s.store.Config(r.Context(), body.Config)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "config not found")
		return
	}
	if !revExists(cfg, body.Rev) {
		writeError(w, r, http.StatusNotFound, "config rev not found")
		return
	}
	// A single dev target must name a known device AND fall within the caller's team
	// scope (GAP-005, VAL-CANTARGET-EVERYWHERE-001): binding a config to a device is a
	// target-naming config-write, so it routes through CanTarget rather than the plain
	// Can the require() gate applied. Owner/Admin (fleet scope) pass through; a
	// delegated TeamAdmin may assign only within a team it administers. The dev's team
	// is resolved from its inventory row; a dev with no team fails closed for a
	// team-scoped principal. (The fleet-wide "*" path is the four-eyes op below and is
	// evaluated BEFORE this, preserving VAL-RBAC-003.)
	if devID, ok := strings.CutPrefix(body.Target, "dev:"); ok {
		dev, err := s.store.Dev(r.Context(), devID)
		if err != nil {
			writeError(w, r, http.StatusNotFound, "device not found")
			return
		}
		if !p.CanTarget(CapDeploy, devTeamTarget(dev)) {
			writeError(w, r, http.StatusForbidden, "assignment target outside your team scope")
			return
		}
	}
	mode := body.Deploy.Mode
	if mode == "" {
		mode = "manual"
	}
	if mode != "manual" && mode != "periodic" {
		writeError(w, r, http.StatusBadRequest, "deploy.mode must be \"manual\" or \"periodic\"")
		return
	}
	spec := store.DeploySpec{Mode: mode, Cadence: body.Deploy.Cadence}
	if mode == "periodic" {
		if _, err := parseCadence(spec.Cadence.Every); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid deploy.cadence.every: "+err.Error())
			return
		}
	}
	if body.Window != nil {
		if err := validateWindow(*body.Window); err != nil {
			writeError(w, r, http.StatusBadRequest, "invalid window: "+err.Error())
			return
		}
	}

	a := store.Assignment{
		Target:    body.Target,
		ConfigID:  body.Config,
		Rev:       body.Rev,
		Deploy:    spec,
		Window:    body.Window,
		CreatedBy: p.Sub,
	}

	if body.Target == "*" {
		// Fleet-wide: create PENDING behind a four-eyes approval. Create the
		// assignment first so the approval can carry its id (the co-sign flips it
		// to active in applyOpLocked/OpAssign). NextDeployAt stays nil while pending.
		a.State = "pending"
		created, err := s.store.CreateAssignment(r.Context(), a)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "assignment create failed")
			return
		}
		appr, err := s.store.CreateApproval(r.Context(), store.Approval{
			Kind:       store.OpAssign,
			Target:     "*",
			ApprovedBy: p.Sub,
			Payload:    map[string]string{"assignment_id": created.ID, "config_id": a.ConfigID, "rev": a.Rev},
		})
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "approval create failed")
			return
		}
		if err := s.store.SetAssignmentApproval(r.Context(), created.ID, appr.ID); err != nil {
			// The four-eyes co-sign flips this assignment active via its approval id;
			// if the link is not persisted the approval can never activate it, so fail
			// rather than return a pending assignment that can never be approved.
			writeError(w, r, http.StatusInternalServerError, "assignment approval link failed")
			return
		}
		created.ApprovalID = appr.ID
		writeJSON(w, r, http.StatusAccepted, map[string]any{
			"pending":     true,
			"approval_id": appr.ID,
			"op":          appr.Kind,
			"assignment":  created,
			"note":        "fleet-wide assignment requires a distinct second approver (four-eyes)",
		})
		return
	}

	// Fleet-wide-EFFECT gate (VAL-ROLL-010, the single chokepoint in
	// fleetwide.go): a "dev:<id>" assignment that RESOLVES to the whole
	// addressable fleet (a one-device fleet) is the same blast-radius op as "*"
	// and parks pending behind a DISTINCT second approver via the identical
	// OpAssign flow — the co-sign flips it active in applyOpLocked.
	if devID, ok := strings.CutPrefix(body.Target, "dev:"); ok &&
		s.fleetWideEffect(r.Context(), []string{devID}) {
		a.State = "pending"
		created, err := s.store.CreateAssignment(r.Context(), a)
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "assignment create failed")
			return
		}
		appr, err := s.store.CreateApproval(r.Context(), store.Approval{
			Kind:       store.OpAssign,
			Target:     body.Target,
			ApprovedBy: p.Sub,
			Payload:    map[string]string{"assignment_id": created.ID, "config_id": a.ConfigID, "rev": a.Rev},
		})
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "approval create failed")
			return
		}
		if err := s.store.SetAssignmentApproval(r.Context(), created.ID, appr.ID); err != nil {
			writeError(w, r, http.StatusInternalServerError, "assignment approval link failed")
			return
		}
		created.ApprovalID = appr.ID
		writeJSON(w, r, http.StatusAccepted, map[string]any{
			"pending":     true,
			"approval_id": appr.ID,
			"op":          appr.Kind,
			"assignment":  created,
			"note":        fleetWideNote,
		})
		return
	}

	// Single dev: active immediately.
	a.State = "active"
	created, err := s.store.CreateAssignment(r.Context(), a)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "assignment create failed")
		return
	}
	if mode == "periodic" {
		if next, err := s.nextDeployAt(created, s.now()); err == nil {
			if err := s.store.SetAssignmentNextDeploy(r.Context(), created.ID, next); err != nil {
				// The assignment is already created and active; the periodic scheduler
				// skips any assignment with a nil next_deploy_at, so a dropped persist
				// would silently never fire it — surface it loudly instead.
				s.log.ErrorContext(r.Context(), "assignment next-deploy persist failed",
					"assignment", created.ID, "err", err)
			} else {
				created.NextDeployAt = &next
			}
		}
	}
	s.PublishFleetEvent(r.Context(), EventAssignmentChanged, map[string]any{"id": created.ID, "target": created.Target})
	writeJSON(w, r, http.StatusCreated, map[string]any{"assignment": created})
}

// handleListAssignments answers GET /v1/assignments (CapReadFleet) — the
// assignment roster the SPA renders (active + pending, with next_deploy_at and
// cadence for periodic ones, VAL-DEPLOY-009).
func (s *Server) handleListAssignments(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	items, err := s.store.Assignments(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "assignments list failed")
		return
	}
	off, lim := pageParams(r)
	page, next := pageSlice(items, off, lim)
	if page == nil {
		page = []store.Assignment{}
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"assignments": page, "next_cursor": next})
}

// handleDeleteAssignment answers DELETE /v1/assignments/{id} (CapDeploy).
func (s *Server) handleDeleteAssignment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	id := r.PathValue("id")
	if err := s.store.DeleteAssignment(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "assignment not found")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleDeployHistory answers GET /v1/deploys (CapReadFleet) — the deploy-history
// log newest-first (VAL-DEPLOY history "history renders").
func (s *Server) handleDeployHistory(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	items, err := s.store.DeployHistory(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "deploy history failed")
		return
	}
	if items == nil {
		items = []store.DeployRecord{}
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deploys": items})
}

// handleListSuggestions answers GET /v1/suggestions (CapConfigWrite) — the
// SuggestionReviewQueue read surface (VAL-DEPLOY-014). ?state=pending filters to
// the unresolved queue.
func (s *Server) handleListSuggestions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapConfigWrite); !ok {
		return
	}
	items, err := s.store.Suggestions(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "suggestions list failed")
		return
	}
	stateFilter := r.URL.Query().Get("state")
	out := make([]store.Suggestion, 0, len(items))
	for _, it := range items {
		if stateFilter != "" && it.State != stateFilter {
			continue
		}
		out = append(out, it)
	}
	off, lim := pageParams(r)
	page, next := pageSlice(out, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{"suggestions": page, "next_cursor": next})
}

// ---- validation helpers -----------------------------------------------------

// validTarget reports whether t is a well-formed deploy target ("*" or "dev:<id>").
func validTarget(t string) bool {
	if t == "*" {
		return true
	}
	dev, ok := strings.CutPrefix(t, "dev:")
	return ok && dev != ""
}

// parseCadence parses a periodic cadence duration ("24h", "1h", "168h"). It must
// be a positive Go duration.
func parseCadence(every string) (time.Duration, error) {
	if strings.TrimSpace(every) == "" {
		return 0, errors.New("cadence.every is required for a periodic deploy")
	}
	d, err := time.ParseDuration(every)
	if err != nil {
		return 0, err
	}
	if d <= 0 {
		return 0, errors.New("cadence.every must be positive")
	}
	return d, nil
}

// validWeekdays is the accepted lower-case weekday set for a deploy window.
var validWeekdays = map[string]bool{
	"mon": true, "tue": true, "wed": true, "thu": true, "fri": true, "sat": true, "sun": true,
}

// validateWindow validates a quiet-hours deploy window: known weekday names,
// HH:MM start/end, and a loadable IANA timezone (VAL-DEPLOY-010).
func validateWindow(win store.DeployWindow) error {
	for _, d := range win.Days {
		if !validWeekdays[strings.ToLower(d)] {
			return errors.New("unknown weekday " + d)
		}
	}
	if win.Start != "" {
		if _, err := time.Parse("15:04", win.Start); err != nil {
			return errors.New("start must be HH:MM")
		}
	}
	if win.End != "" {
		if _, err := time.Parse("15:04", win.End); err != nil {
			return errors.New("end must be HH:MM")
		}
	}
	if win.TZ != "" {
		if _, err := time.LoadLocation(win.TZ); err != nil {
			return errors.New("unknown timezone " + win.TZ)
		}
	}
	return nil
}
