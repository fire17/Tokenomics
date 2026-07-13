package server

import (
	"net/http"
	"time"
)

// New rollout routes (mission-003, VAL-ROLL-005 dry-run · VAL-ROLL-009 manual
// rollback). W-ROLL's owner lane died on the account's weekly agent limit; main
// implemented these against W-FOUND's contract. The additive pct/start_at fields ride
// the EXISTING POST /v1/rollouts body (rollout.go) — no new route.
//
// ⚠️ Percent rings, tag:/segment: selectors, and anything else that can resolve to
// every device route through the single s.fleetWideEffect gate (fleetwide.go) via
// s.rolloutReach — the union over RINGS, not the target label (VAL-ROLL-010).
//
// Routes (registered in routes.go):
//   POST /v1/rollouts/preview        CapDeploy  dry-run blast radius — writes
//        NOTHING, so deliberately NOT CSRF/idempotency wrapped (the
//        configs-preview precedent; the exemption is stated per VAL-ROLL-005)
//   POST /v1/rollouts/{id}/rollback  CapDeploy  mutation (CSRF+idempotency
//        wrapped; reuses the engine's rollbackLocked machinery)

// handleRolloutPreview answers POST /v1/rollouts/preview: what WOULD this rollout do?
// It takes the same body as POST /v1/rollouts and returns the blast radius — per-ring
// membership, total reach, and whether the request would park behind four-eyes.
//
// A DRY-RUN THAT REASONS SEPARATELY FROM THE REAL PATH IS WORSE THAN NO DRY-RUN: it
// gets trusted precisely when it is wrong. So this handler does not model the
// decision, it makes it — calling the SAME buildRings, resolveRingMembers,
// rolloutReach, fleetWideEffect and CanTarget the real create calls, and reporting
// their actual answers. A guard test pins that the preview's verdict matches what
// create then does (VAL-ROLL-005).
//
// It writes nothing — no rollout stored, no approval queued, no audit row — hence the
// deliberate CSRF/idempotency exemption (the configs-preview precedent).
func (s *Server) handleRolloutPreview(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	var body rolloutReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if body.Rev == "" || body.Target == "" {
		writeError(w, r, http.StatusBadRequest, "rev and target are required")
		return
	}
	rings, err := s.buildRings(body)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, err.Error())
		return
	}

	ctx := r.Context()
	// The same membership snapshot startRollout would take — pct truncation included —
	// so these are the devices that would really be deployed to, not an estimate of them.
	for _, ring := range rings {
		ring.Members = s.resolveRingMembers(ctx, ring)
	}
	reach := s.rolloutReach(ctx, body.Target, rings)
	fleetWide := s.fleetWideEffect(ctx, reach)

	// Authorization is REPORTED, not enforced: a preview that 403s teaches the caller
	// nothing about the blast radius, and this endpoint writes nothing. The real create
	// enforces it — and the preview names exactly which selector would refuse.
	var unauthorized []string
	for _, sel := range append([]string{body.Target}, ringSelectors(rings)...) {
		if !p.CanTarget(CapDeploy, sel) {
			unauthorized = append(unauthorized, sel)
		}
	}

	ringViews := make([]map[string]any, 0, len(rings))
	for _, ring := range rings {
		ringViews = append(ringViews, map[string]any{
			"name":     ring.Name,
			"selector": ring.Selector,
			"pct":      ring.Pct,
			// The device ids, not merely a count: a blast radius you cannot inspect is
			// not a blast radius you can approve.
			"members": ring.Members,
			"count":   len(ring.Members),
		})
	}

	out := map[string]any{
		"dry_run":    true,
		"target":     body.Target,
		"rings":      ringViews,
		"reach":      len(reach),
		"reach_devs": reach,
		"fleet_wide": fleetWide,
		"would_park": fleetWide,
		"writes":     "nothing — this endpoint stores no rollout, queues no approval, and emits no audit row",
	}
	if fleetWide {
		out["note"] = fleetWideNote
	}
	if len(unauthorized) > 0 {
		out["would_forbid"] = unauthorized
		out["forbid_note"] = "these selectors are outside your team scope — the real create returns 403"
	}
	writeJSON(w, r, http.StatusOK, out)
}

// handleRolloutRollback answers POST /v1/rollouts/{id}/rollback — the MANUAL rollback
// (VAL-ROLL-009), the human twin of the engine's automatic threshold rollback. It
// reuses rollbackLocked, so a hand-pulled rollback is the same operation as an
// auto-rollback: same unwind, same audit row, same rail event. A second implementation
// here would be a second behavior to keep in sync, and the one that drifts is always
// the one nobody exercises.
//
// Idempotent by STATE, not merely by the idempotency wrapper: rolling back an
// already-rolled-back rollout returns its current view rather than an error. Someone
// hitting rollback twice during an incident must not get a 4xx that reads like "it
// didn't work" — the desired state is already true.
func (s *Server) handleRolloutRollback(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	id := r.PathValue("id")

	s.rolloutMu.Lock()
	defer s.rolloutMu.Unlock()
	ro := s.rolloutsByID[id]
	if ro == nil {
		writeError(w, r, http.StatusNotFound, "rollout not found")
		return
	}
	// Authorize against what the rollout REACHES (its rings), not the label it carries
	// — the same rule create applies. A team-scoped admin must not roll back a rollout
	// that touches devices outside their scope.
	for _, sel := range append([]string{ro.Target}, ringSelectors(ro.Rings)...) {
		if !p.CanTarget(CapDeploy, sel) {
			writeError(w, r, http.StatusForbidden, "rollout target outside your team scope")
			return
		}
	}
	if ro.State == RolloutRolledBack {
		writeJSON(w, r, http.StatusOK, s.rolloutView(ro)) // already there; not an error
		return
	}
	s.rollbackLocked(r.Context(), ro, "manual rollback by "+p.Sub, s.now())
	writeJSON(w, r, http.StatusOK, s.rolloutView(ro))
}

// startAtOK reports whether a scheduled rollout may enter ring0 yet. A zero StartAt
// means "now" — scheduling is opt-in, so the unscheduled path is unchanged.
func startAtOK(ro *RolloutStatus, now time.Time) bool {
	return ro.StartAt.IsZero() || !now.Before(ro.StartAt)
}
