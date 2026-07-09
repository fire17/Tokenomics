package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"tokenomics/internal/store"
)

// deployAssignment executes the MANUAL deploy of an existing assignment
// (VAL-DEPLOY-007): it records an immutable deploy-history row and broadcasts an
// assignment-changed event. A fleet-wide assignment that is still PENDING
// four-eyes approval is REFUSED with 409 — it does not execute until a distinct
// approver co-signs (VAL-DEPLOY-003). The audit middleware records the deploy as
// a privileged mutation (audit entry per deploy).
func (s *Server) deployAssignment(w http.ResponseWriter, r *http.Request, p Principal, id string) {
	a, err := s.store.Assignment(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "assignment not found")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "assignment lookup failed")
		return
	}
	if a.State == "pending" {
		// Fleet-wide four-eyes gate: the assignment is queued for a distinct
		// approver and must NOT execute until approved (VAL-DEPLOY-003).
		writeError(w, r, http.StatusConflict, "assignment pending four-eyes approval; deploy blocked until approved")
		return
	}
	rec, err := s.store.RecordDeploy(r.Context(), store.DeployRecord{
		AssignmentID: a.ID,
		Target:       a.Target,
		ConfigID:     a.ConfigID,
		Rev:          a.Rev,
		Mode:         "manual",
		Actor:        p.Sub,
		At:           s.now(),
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "deploy record failed")
		return
	}
	s.PublishFleetEvent(r.Context(), EventAssignmentChanged, map[string]any{
		"id": a.ID, "target": a.Target, "deploy_id": rec.ID, "mode": "manual",
	})
	writeJSON(w, r, http.StatusOK, map[string]any{
		"deployed": true, "assignment_id": a.ID, "target": a.Target, "deploy_id": rec.ID,
	})
}

// nextDeployAt computes the next periodic run time for an assignment: from +
// cadence (VAL-DEPLOY-009). The Window is a fire-time CONSTRAINT, not part of the
// cadence math (distinct concerns, VAL-DEPLOY-010) — it is enforced at fire time
// by withinWindow. Returns an error for a non-periodic/invalid cadence.
func (s *Server) nextDeployAt(a store.Assignment, from time.Time) (time.Time, error) {
	if a.Deploy.Mode != "periodic" {
		return time.Time{}, errors.New("not a periodic assignment")
	}
	d, err := parseCadence(a.Deploy.Cadence.Every)
	if err != nil {
		return time.Time{}, err
	}
	return from.Add(d).UTC(), nil
}

// withinWindow reports whether t falls inside the quiet-hours window (day set +
// HH:MM start/end in the window's timezone). An empty window field is
// unconstrained. A start>end window wraps past midnight. (VAL-DEPLOY-010)
func withinWindow(win store.DeployWindow, t time.Time) bool {
	loc := time.UTC
	if win.TZ != "" {
		if l, err := time.LoadLocation(win.TZ); err == nil {
			loc = l
		}
	}
	lt := t.In(loc)
	if len(win.Days) > 0 {
		day := strings.ToLower(lt.Weekday().String())[:3]
		ok := false
		for _, d := range win.Days {
			if strings.ToLower(d) == day {
				ok = true
				break
			}
		}
		if !ok {
			return false
		}
	}
	if win.Start != "" && win.End != "" {
		cur := lt.Format("15:04")
		if win.Start <= win.End {
			if cur < win.Start || cur > win.End {
				return false
			}
		} else { // wraps midnight
			if cur < win.Start && cur > win.End {
				return false
			}
		}
	}
	return true
}

// runDuePeriodicDeploys is one scheduler tick: it fires every active periodic
// assignment whose next_deploy_at has arrived and whose quiet-hours window (if
// any) currently permits a run, recording a deploy-history row (mode="periodic")
// + an audit entry and advancing next_deploy_at by the cadence. This is the
// server-side loop the periodic deploy declares (VAL-DEPLOY-008); the SPA runs no
// timer. It returns the number of runs fired (for tests/diagnostics).
func (s *Server) runDuePeriodicDeploys(ctx context.Context, now time.Time) int {
	items, err := s.store.Assignments(ctx)
	if err != nil {
		return 0
	}
	fired := 0
	for _, a := range items {
		if a.State != "active" || a.Deploy.Mode != "periodic" || a.NextDeployAt == nil {
			continue
		}
		if a.NextDeployAt.After(now) {
			continue // not due yet
		}
		if a.Window != nil && !withinWindow(*a.Window, now) {
			continue // due, but quiet-hours currently forbid a run — defer
		}
		rec, err := s.store.RecordDeploy(ctx, store.DeployRecord{
			AssignmentID: a.ID,
			Target:       a.Target,
			ConfigID:     a.ConfigID,
			Rev:          a.Rev,
			Mode:         "periodic",
			Actor:        "scheduler",
			At:           now,
		})
		if err != nil {
			continue
		}
		// Advance next_deploy_at by the cadence; skip missed windows if the server
		// was down so a backlog does not burst.
		d, cerr := parseCadence(a.Deploy.Cadence.Every)
		if cerr != nil {
			continue
		}
		next := a.NextDeployAt.Add(d)
		if !next.After(now) {
			next = now.Add(d)
		}
		if err := s.store.SetAssignmentNextDeploy(ctx, a.ID, next); err != nil {
			// The deploy is already recorded; if advancing next_deploy_at fails the
			// assignment stays due and re-fires next tick, so log loudly rather than
			// swallow it (a later successful tick re-advances it).
			s.log.ErrorContext(ctx, "periodic next-deploy advance failed",
				"assignment", a.ID, "err", err)
		}
		// A periodic fire happens off the HTTP path, so the audit middleware does
		// not see it — one bus publish records the durable audit row (Audit) AND the
		// live assignment-changed SSE rail (Fleet), the same auditFromEvent path the
		// mutation middleware uses.
		s.bus.publish(ctx, Event{
			Kind: "deploy.periodic", Actor: "scheduler", Role: "system", Target: a.Target,
			Detail:    map[string]string{"assignment_id": a.ID, "deploy_id": rec.ID, "rev": a.Rev},
			Audit:     true,
			Fleet:     true,
			FleetName: EventAssignmentChanged,
			Payload:   map[string]any{"id": a.ID, "target": a.Target, "deploy_id": rec.ID, "mode": "periodic"},
		})
		fired++
	}
	return fired
}

// StartDeployScheduler runs the periodic-deploy loop on a ticker until ctx is
// cancelled (graceful shutdown) or the SSE drain fires. It is the server-side
// firing loop for periodic assignments (VAL-DEPLOY-008). The binary starts it;
// tests call runDuePeriodicDeploys directly with a pinned clock.
func (s *Server) StartDeployScheduler(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = 30 * time.Second
	}
	go func() {
		t := time.NewTicker(interval)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-s.stopSSE:
				return
			case <-t.C:
				now := s.now()
				s.runDuePeriodicDeploys(ctx, now)
				// The staged-rollout engine advances on the same tick + clock
				// (revamp B3): promote approved pending rollouts and advance/roll-back
				// running ones. No separate goroutine — one loop, one clock seam.
				s.evaluateRollouts(ctx, now)
			}
		}
	}()
}
