package server

import (
	"context"
	"errors"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"tokenomics/internal/store"
)

// Staged-rollout ring/wave engine (revamp B3). It makes deploy execution REAL:
// a config rev progresses across the fleet in ORDERED rings (pending→ring0→…→
// complete) with a per-ring dwell + success/failure thresholds, and it
// AUTO-ROLLS-BACK the whole rollout when a ring breaches its failure threshold
// or times out below success. Progression is driven off the deploy scheduler
// tick (evaluateRollouts) using the same injected clock as the periodic
// scheduler — never a scattered time.Now — so tests pin it deterministically.
//
// Membership is resolved from fleet targeting (team/dev/"*" selectors) and
// SNAPSHOTTED at start for determinism. A device is judged "applied" when its
// latest post-entry report is on the target rev and converged; "failed" when it
// reports violations or fails to converge on the target rev. Ring-by-ring state
// is surfaced by GET /v1/rollouts[/{id}] and every transition is recorded as a
// durable DeployRecord row (Mode="rollout"/"rollback") + an audit entry, and
// broadcast as a `rollout` SSE event the SPA rail folds live.
//
// Fleet-wide ("*") rollouts keep the four-eyes gate: they are created State=
// "pending" behind a distinct-approver approval and do NOT enter ring0 until the
// approval is co-signed (VAL-RBAC-003) — the engine never bypasses it.

// Rollout lifecycle states.
const (
	RolloutPending    = "pending"     // awaiting four-eyes approval (target="*")
	RolloutRunning    = "running"     // a ring is active
	RolloutComplete   = "complete"    // every ring passed
	RolloutRolledBack = "rolled_back" // a ring breached failure/timeout, or aborted
)

// Ring states.
const (
	ringPending = "pending"
	ringActive  = "active"
	ringPassed  = "passed"
	ringFailed  = "failed"
)

// Default thresholds/dwell when a request omits them.
const (
	defaultDwell            = 5 * time.Minute
	defaultRingTimeout      = 30 * time.Minute
	defaultSuccessThreshold = 1.0
	defaultFailureThreshold = 0.5
)

// RingState is one ring of a rollout — its selector, snapshotted membership, and
// live applied/failed tallies. Durations are carried internally and rendered as
// seconds in the JSON view (ringView).
type RingState struct {
	Name     string `json:"name"`
	Selector string `json:"selector"` // "*" | "team:<id>" | "dev:<id>" | "tag:<t>" | "segment:<id>"
	// Pct optionally narrows the ring to a fraction (0,1] of what Selector resolves to
	// — the canary ring ("10% of the fleet, then everyone"). Zero means "no truncation",
	// so it is purely additive. The truncation is applied in resolveRingMembers ALONE,
	// which is what both the four-eyes gate and the engine call: if the gate measured
	// the untruncated set and the engine deployed a truncated one (or vice versa), the
	// blast radius approved would not be the blast radius shipped.
	Pct       float64   `json:"pct,omitempty"`
	Members   []string  `json:"members"`
	Applied   []string  `json:"applied"`
	Failed    []string  `json:"failed"`
	State     string    `json:"state"` // pending|active|passed|failed
	EnteredAt time.Time `json:"entered_at,omitempty"`

	Dwell   time.Duration `json:"-"`
	Timeout time.Duration `json:"-"`
	Success float64       `json:"success_threshold"`
	Failure float64       `json:"failure_threshold"`
}

// RolloutStatus is a live staged rollout. It is the status endpoint's shape and
// the engine's working state (guarded by Server.rolloutMu).
type RolloutStatus struct {
	ID           string       `json:"id"`
	AssignmentID string       `json:"assignment_id,omitempty"`
	ConfigID     string       `json:"config_id"`
	Rev          string       `json:"rev"`
	Target       string       `json:"target"`
	State        string       `json:"state"`
	Rings        []*RingState `json:"rings"`
	CurrentRing  int          `json:"current_ring"`
	Reason       string       `json:"reason,omitempty"`
	ApprovalID   string       `json:"approval_id,omitempty"`
	// StartAt defers ring0 to a maintenance window. It gates the DEPLOY, never the
	// four-eyes approval: a scheduled fleet-wide rollout queues its approval at create
	// time and simply waits for both (approved AND due), because an approval collected
	// after the deploy has already begun approves nothing.
	StartAt   time.Time `json:"start_at,omitempty"`
	CreatedBy string    `json:"created_by,omitempty"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ---- create/list/status/abort HTTP surface ---------------------------------

// ringSpecReq is one ring in a rollout create request.
type ringSpecReq struct {
	Name             string  `json:"name"`
	Selector         string  `json:"selector"`      // "*" | "team:<id>" | "dev:<id>" | "tag:<t>" | "segment:<id>"
	Pct              float64 `json:"pct,omitempty"` // (0,1] — canary fraction of what Selector resolves to
	DwellSeconds     int     `json:"dwell_s,omitempty"`
	TimeoutSeconds   int     `json:"timeout_s,omitempty"`
	SuccessThreshold float64 `json:"success_threshold,omitempty"`
	FailureThreshold float64 `json:"failure_threshold,omitempty"`
}

// rolloutReq is the POST /v1/rollouts body: a config rev + ordered rings. When
// rings is empty a single ring is synthesized from target. Target is the
// blast-radius key for the four-eyes gate ("*" ⇒ distinct-approver required).
type rolloutReq struct {
	ConfigID string        `json:"config_id"`
	Rev      string        `json:"rev"`
	Target   string        `json:"target"`
	Rings    []ringSpecReq `json:"rings,omitempty"`
	// StartAt optionally defers ring0 (the maintenance-window rollout). Zero means
	// "start now", so scheduling is opt-in. It defers the DEPLOY, never the four-eyes
	// gate: a scheduled fleet-wide rollout still parks for its second approver at
	// create time, because an approval collected after the fact approves nothing.
	StartAt          time.Time `json:"start_at,omitempty"`
	DwellSeconds     int       `json:"dwell_s,omitempty"`
	TimeoutSeconds   int       `json:"timeout_s,omitempty"`
	SuccessThreshold float64   `json:"success_threshold,omitempty"`
	FailureThreshold float64   `json:"failure_threshold,omitempty"`
}

// handleCreateRollout answers POST /v1/rollouts. It requires CapDeploy. A
// fleet-wide ("*") rollout is QUEUED behind a distinct-approver four-eyes
// approval and created State="pending" — it does not enter ring0 until the
// approval is co-signed (VAL-RBAC-003); the engine starts it on the next tick.
// A scoped (team/dev) rollout is authorized in-scope via CanTarget and starts
// immediately at ring0.
func (s *Server) handleCreateRollout(w http.ResponseWriter, r *http.Request) {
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

	now := s.now()
	ro := &RolloutStatus{
		ID:        newRolloutID(),
		ConfigID:  body.ConfigID,
		Rev:       body.Rev,
		Target:    body.Target,
		Rings:     rings,
		StartAt:   body.StartAt,
		CreatedBy: p.Sub,
		CreatedAt: now,
		UpdatedAt: now,
	}

	// Four-eyes gate on EFFECT, not on spelling. A literal `Target == "*"` test reads
	// the request's wording; fleetWideEffect resolves membership and asks what the
	// rollout actually REACHES. Once an org-default team exists (VAL-TEAM-006),
	// `team:<org-default>` addresses every device while never spelling "*", so the
	// literal test would wave a whole-fleet rollout through on ONE approver — CanTarget
	// cannot catch it (it returns true for any target a fleet-scoped principal names).
	// This is the single chokepoint every fleet-reaching mutation shares (fleetwide.go).
	//
	// REACH IS THE UNION OVER RINGS, NOT Target. Target is a label; the RINGS are what
	// gets deployed to (startRollout resolves ring.Selector, not Target). Gating on
	// Target alone left a back door wide enough to drive the whole fleet through:
	// `{"target":"dev:d1","rings":[{"selector":"*"}]}` — the narrowest target the API
	// can express, carrying a ring that addresses every device. It passed the gate as
	// obviously-scoped and deployed fleet-wide on one approver, with the audit row
	// reading `target: dev:d1`. Same bug class as the whole-fleet team, one field over.
	reach := s.rolloutReach(r.Context(), body.Target, rings)
	if s.fleetWideEffect(r.Context(), reach) {
		// Fleet-wide four-eyes gate: queue a distinct-approver approval and park the
		// rollout pending. The engine promotes it to ring0 once co-signed.
		appr, err := s.store.CreateApproval(r.Context(), store.Approval{
			Kind: store.OpDeploy,
			// The approval records the target as REQUESTED, not the "*" the gate
			// decided it amounts to — an auditor must see what was actually asked for.
			Target:     body.Target,
			ApprovedBy: p.Sub,
			Payload:    map[string]string{"rollout_id": ro.ID, "config_id": ro.ConfigID, "rev": ro.Rev},
		})
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "approval create failed")
			return
		}
		ro.State = RolloutPending
		ro.ApprovalID = appr.ID
		s.storeRollout(ro)
		writeJSON(w, r, http.StatusAccepted, map[string]any{
			"pending": true, "rollout_id": ro.ID, "approval_id": appr.ID, "target": body.Target,
			"note": "fleet-wide rollout requires a distinct second approver (four-eyes)",
		})
		return
	}

	// Scoped rollout: authorize EVERY selector that resolves to devices, not just the
	// one the request calls "target". Authorizing Target alone let a team-scoped admin
	// name their own team (authorized) and carry a ring selecting a foreign team —
	// deploying outside their scope while the check looked the other way.
	for _, sel := range append([]string{body.Target}, ringSelectors(rings)...) {
		if !p.CanTarget(CapDeploy, sel) {
			writeError(w, r, http.StatusForbidden, "rollout target outside your team scope")
			return
		}
	}
	// A scheduled rollout parks until its window opens; the engine starts it on the
	// tick that passes StartAt. It is NOT "running" in the meantime — reporting it as
	// running would show a deploy in flight that has touched nothing.
	if !startAtOK(ro, now) {
		ro.State = RolloutPending
		s.storeRollout(ro)
		s.rolloutMu.Lock()
		view := s.rolloutView(ro)
		s.rolloutMu.Unlock()
		writeJSON(w, r, http.StatusAccepted, view)
		return
	}
	s.storeRollout(ro)
	s.rolloutMu.Lock()
	s.startRollout(r.Context(), ro, now)
	view := s.rolloutView(ro)
	s.rolloutMu.Unlock()
	writeJSON(w, r, http.StatusCreated, view)
}

// handleListRollouts answers GET /v1/rollouts (creation order). CapDeploy-gated.
func (s *Server) handleListRollouts(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	s.rolloutMu.Lock()
	out := make([]map[string]any, 0, len(s.rolloutOrder))
	for _, id := range s.rolloutOrder {
		if ro := s.rolloutsByID[id]; ro != nil {
			out = append(out, s.rolloutView(ro))
		}
	}
	s.rolloutMu.Unlock()
	writeJSON(w, r, http.StatusOK, map[string]any{"rollouts": out, "count": len(out)})
}

// handleRolloutStatus answers GET /v1/rollouts/{id} — ring-by-ring progress.
func (s *Server) handleRolloutStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	id := r.PathValue("id")
	s.rolloutMu.Lock()
	ro := s.rolloutsByID[id]
	var view map[string]any
	if ro != nil {
		view = s.rolloutView(ro)
	}
	s.rolloutMu.Unlock()
	if ro == nil {
		writeError(w, r, http.StatusNotFound, "rollout not found")
		return
	}
	writeJSON(w, r, http.StatusOK, view)
}

// handleAbortRollout answers POST /v1/rollouts/{id}/abort — a manual halt that
// auto-rolls-back the rollout (records a rollback row + emits a halted rail).
// CapDeploy-gated; a fleet-wide rollout's abort is in-scope for any deployer
// because halting is strictly safer than progressing.
func (s *Server) handleAbortRollout(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	id := r.PathValue("id")
	s.rolloutMu.Lock()
	ro := s.rolloutsByID[id]
	if ro == nil {
		s.rolloutMu.Unlock()
		writeError(w, r, http.StatusNotFound, "rollout not found")
		return
	}
	if ro.State == RolloutComplete || ro.State == RolloutRolledBack {
		view := s.rolloutView(ro)
		s.rolloutMu.Unlock()
		writeJSON(w, r, http.StatusOK, view)
		return
	}
	s.rollbackLocked(r.Context(), ro, "aborted by "+p.Sub, s.now())
	view := s.rolloutView(ro)
	s.rolloutMu.Unlock()
	writeJSON(w, r, http.StatusOK, view)
}

// ---- construction ----------------------------------------------------------

// buildRings validates the request and materializes the ordered RingState slice,
// defaulting dwell/timeout/thresholds and synthesizing a single ring from Target
// when none are supplied.
func (s *Server) buildRings(body rolloutReq) ([]*RingState, error) {
	specs := body.Rings
	if len(specs) == 0 {
		specs = []ringSpecReq{{Name: "ring0", Selector: body.Target}}
	}
	rings := make([]*RingState, 0, len(specs))
	for i, sp := range specs {
		sel := strings.TrimSpace(sp.Selector)
		if sel == "" {
			return nil, errors.New("ring selector is required")
		}
		if !validSelector(sel) {
			return nil, errors.New("ring selector must be \"*\", \"team:<id>\", \"dev:<id>\", \"tag:<t>\" or \"segment:<id>\"")
		}
		name := sp.Name
		if name == "" {
			name = "ring" + itoa(i)
		}
		rings = append(rings, &RingState{
			Name:     name,
			Selector: sel,
			Pct:      clampFrac(sp.Pct),
			State:    ringPending,
			Dwell:    pickDwell(sp.DwellSeconds, body.DwellSeconds),
			Timeout:  pickTimeout(sp.TimeoutSeconds, body.TimeoutSeconds),
			Success:  pickThreshold(sp.SuccessThreshold, body.SuccessThreshold, defaultSuccessThreshold),
			Failure:  pickThreshold(sp.FailureThreshold, body.FailureThreshold, defaultFailureThreshold),
		})
	}
	return rings, nil
}

// rolloutReach is the rollout's true blast radius: every device any ring will touch,
// unioned with the declared target. It is what the four-eyes gate measures, because a
// rollout deploys to its RINGS — Target is only the label the request chose for
// itself, and a label cannot be trusted to describe a reach.
//
// A selector resolveMembers cannot expand contributes nothing, which is safe ONLY
// because validSelector and resolveMembers are kept in lockstep (see below): an
// unexpandable selector is rejected at the door rather than silently reaching nothing
// and looking scoped.
func (s *Server) rolloutReach(ctx context.Context, target string, rings []*RingState) []string {
	seen := map[string]bool{}
	var out []string
	add := func(devs []string) {
		for _, dev := range devs {
			if !seen[dev] {
				seen[dev] = true
				out = append(out, dev)
			}
		}
	}
	// The target contributes its own resolution: a rollout is authorized and audited
	// against it, and buildRings synthesizes ring0 from it when no rings are given.
	add(s.resolveMembers(ctx, target))
	for _, ring := range rings {
		add(s.resolveRingMembers(ctx, ring)) // pct-truncated — the set that really ships
	}
	return out
}

// resolveRingMembers is the ONE place a ring's membership is decided: resolve the
// selector, then apply Pct. Both the four-eyes gate (via rolloutReach) and the engine
// (via startRollout) call it, so the set that gets approved is by construction the set
// that gets deployed to. Two separate derivations would be two chances to disagree,
// and the disagreement would be discovered in production.
//
// Truncation is DETERMINISTIC (sorted device ids, take the first ceil(pct·n)): a
// canary ring must be reproducible — the same 10% every tick, or the ring's tallies
// count different devices on every evaluation and the thresholds mean nothing. Any
// pct in (0,1) keeps at least ONE device: a 1%-of-3-devices canary that rounds down to
// zero would sail through as a vacuously-successful ring and promote straight to the
// next one, which is the opposite of what a canary is for.
func (s *Server) resolveRingMembers(ctx context.Context, ring *RingState) []string {
	members := s.resolveMembers(ctx, ring.Selector)
	pct := clampFrac(ring.Pct)
	if pct <= 0 || pct >= 1 || len(members) == 0 {
		return members
	}
	sorted := append([]string(nil), members...)
	sort.Strings(sorted)
	n := int(math.Ceil(pct * float64(len(sorted))))
	if n < 1 {
		n = 1
	}
	return sorted[:n]
}

// ringSelectors lists each ring's selector — every string that will be resolved to
// devices at start, and therefore every string that must be authorized.
func ringSelectors(rings []*RingState) []string {
	out := make([]string, 0, len(rings))
	for _, ring := range rings {
		out = append(out, ring.Selector)
	}
	return out
}

func validSelector(sel string) bool {
	if sel == "*" {
		return true
	}
	// Every grammar accepted here MUST be expandable by resolveMembers — that function is
	// what the four-eyes chokepoint measures reach with, and a selector it cannot expand
	// resolves to the empty set, i.e. "reaches nothing". Accepting a grammar the resolver
	// does not know would let a whole-fleet target look scoped and skip the second
	// approver. Keep the two in lockstep.
	for _, prefix := range []string{"team:", "dev:", "tag:", "segment:"} {
		if id, ok := strings.CutPrefix(sel, prefix); ok && id != "" {
			return true
		}
	}
	return false
}

func pickDwell(ringS, defS int) time.Duration {
	if ringS > 0 {
		return time.Duration(ringS) * time.Second
	}
	if defS > 0 {
		return time.Duration(defS) * time.Second
	}
	return defaultDwell
}

func pickTimeout(ringS, defS int) time.Duration {
	if ringS > 0 {
		return time.Duration(ringS) * time.Second
	}
	if defS > 0 {
		return time.Duration(defS) * time.Second
	}
	return defaultRingTimeout
}

func pickThreshold(ring, def, fallback float64) float64 {
	if ring > 0 {
		return clampFrac(ring)
	}
	if def > 0 {
		return clampFrac(def)
	}
	return fallback
}

func clampFrac(f float64) float64 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

func (s *Server) storeRollout(ro *RolloutStatus) {
	s.rolloutMu.Lock()
	s.rolloutsByID[ro.ID] = ro
	s.rolloutOrder = append(s.rolloutOrder, ro.ID)
	s.rolloutMu.Unlock()
}

// ---- engine driver ---------------------------------------------------------

// evaluateRollouts is one engine tick: it promotes approved pending rollouts to
// ring0 and advances/rolls-back every running rollout. It uses the injected
// clock (now) so tests drive it deterministically — no sleeps. It is called from
// the deploy scheduler goroutine and directly by tests.
func (s *Server) evaluateRollouts(ctx context.Context, now time.Time) {
	// Snapshot the working set under the lock, then evaluate each (evaluate takes
	// the lock itself per-rollout) to keep the critical section small.
	s.rolloutMu.Lock()
	ids := append([]string(nil), s.rolloutOrder...)
	s.rolloutMu.Unlock()
	for _, id := range ids {
		s.rolloutMu.Lock()
		ro := s.rolloutsByID[id]
		if ro == nil {
			s.rolloutMu.Unlock()
			continue
		}
		switch ro.State {
		case RolloutPending:
			s.maybeStartPending(ctx, ro, now)
		case RolloutRunning:
			s.advanceRunning(ctx, ro, now)
		}
		s.rolloutMu.Unlock()
	}
}

// maybeStartPending promotes a four-eyes-gated rollout once its approval is
// co-signed, or aborts it if the approval was rejected/expired. Caller holds
// rolloutMu.
func (s *Server) maybeStartPending(ctx context.Context, ro *RolloutStatus, now time.Time) {
	// A rollout can be pending on TWO independent gates — a four-eyes approval and a
	// scheduled window — and it must clear BOTH. Treating them as one (start as soon as
	// approved; or start as soon as due) would let a scheduled fleet-wide rollout
	// deploy on its window without its second approver, or an approved one jump its
	// maintenance window.
	if ro.ApprovalID == "" {
		if startAtOK(ro, now) {
			s.startRollout(ctx, ro, now)
		}
		return
	}
	appr, err := s.store.Approval(ctx, ro.ApprovalID)
	if err != nil {
		return // approval not yet resolvable; retry next tick
	}
	switch appr.State {
	case "approved":
		if startAtOK(ro, now) {
			s.startRollout(ctx, ro, now)
		}
	case "rejected":
		ro.State = RolloutRolledBack
		ro.Reason = "four-eyes approval rejected"
		ro.UpdatedAt = now
	}
}

// startRollout enters ring0: snapshots every ring's membership from fleet
// targeting (deterministic), marks the rollout running, and enters the first
// ring. Caller must hold rolloutMu (or hold the rollout exclusively at create).
func (s *Server) startRollout(ctx context.Context, ro *RolloutStatus, now time.Time) {
	// Snapshot membership for ALL rings up front so progression pct is stable. This is
	// the SAME resolver the four-eyes gate measured reach with (resolveRingMembers,
	// pct included) — the set approved is the set deployed to.
	for _, ring := range ro.Rings {
		ring.Members = s.resolveRingMembers(ctx, ring)
	}
	ro.State = RolloutRunning
	ro.CurrentRing = 0
	ro.UpdatedAt = now
	s.enterRing(ctx, ro, 0, now)
}

// enterRing activates ring i: stamps EnteredAt, records a durable rollout
// DeployRecord + audit row, and broadcasts the rail pct. Caller holds rolloutMu.
func (s *Server) enterRing(ctx context.Context, ro *RolloutStatus, i int, now time.Time) {
	ring := ro.Rings[i]
	ring.State = ringActive
	ring.EnteredAt = now
	ro.CurrentRing = i
	ro.UpdatedAt = now
	if _, err := s.store.RecordDeploy(ctx, store.DeployRecord{
		AssignmentID: ro.AssignmentID,
		Target:       ring.Selector,
		ConfigID:     ro.ConfigID,
		Rev:          ro.Rev,
		Mode:         "rollout",
		Actor:        ro.CreatedBy,
		Ring:         ring.Name,
		At:           now,
	}); err != nil {
		s.log.ErrorContext(ctx, "rollout deploy-record failed", "rollout", ro.ID, "ring", ring.Name, "err", err)
	}
	// One bus publish: the durable audit row AND the live SSE rail the SPA folds.
	s.bus.publish(ctx, s.rolloutRailEvent(ro, "rollout.ring_enter", ring.Selector,
		map[string]string{"rollout_id": ro.ID, "ring": ring.Name, "rev": ro.Rev}))
}

// advanceRunning recomputes the active ring's applied/failed tallies and either
// auto-rolls-back (failure threshold breached, or timed out below success),
// advances to the next ring (success threshold met AND dwell elapsed), or waits.
// Caller holds rolloutMu.
func (s *Server) advanceRunning(ctx context.Context, ro *RolloutStatus, now time.Time) {
	ring := ro.Rings[ro.CurrentRing]
	s.tally(ctx, ring, ro.Rev)

	total := len(ring.Members)
	appliedFrac, failedFrac := 1.0, 0.0 // empty ring is vacuously satisfied
	if total > 0 {
		appliedFrac = float64(len(ring.Applied)) / float64(total)
		failedFrac = float64(len(ring.Failed)) / float64(total)
	}

	// Auto-rollback: a ring that breaches its failure threshold halts the whole
	// rollout — the blast radius never widens past a failing ring (revamp B3).
	if failedFrac >= ring.Failure {
		ring.State = ringFailed
		s.rollbackLocked(ctx, ro, "ring "+ring.Name+" failure threshold breached", now)
		return
	}

	elapsed := now.Sub(ring.EnteredAt)
	dwellElapsed := elapsed >= ring.Dwell
	timedOut := ring.Timeout > 0 && elapsed >= ring.Timeout

	if appliedFrac >= ring.Success && dwellElapsed {
		s.passRing(ctx, ro, now)
		return
	}
	if timedOut {
		// Timed out without reaching success ⇒ roll back rather than widen blindly.
		ring.State = ringFailed
		s.rollbackLocked(ctx, ro, "ring "+ring.Name+" timed out below success threshold", now)
		return
	}
	// Still converging — publish the live rail so the SPA reflects partial fill.
	ro.UpdatedAt = now
	s.bus.publish(ctx, s.rolloutRailEvent(ro, "rollout.progress", "", nil))
}

// passRing marks the current ring passed and either enters the next ring or
// completes the rollout. Caller holds rolloutMu.
func (s *Server) passRing(ctx context.Context, ro *RolloutStatus, now time.Time) {
	ro.Rings[ro.CurrentRing].State = ringPassed
	next := ro.CurrentRing + 1
	if next >= len(ro.Rings) {
		ro.State = RolloutComplete
		ro.UpdatedAt = now
		s.bus.publish(ctx, s.rolloutRailEvent(ro, "rollout.complete", ro.Target,
			map[string]string{"rollout_id": ro.ID, "rev": ro.Rev}))
		return
	}
	s.enterRing(ctx, ro, next, now)
}

// rollbackLocked halts a rollout: records a durable rollback DeployRecord + audit
// row and broadcasts a halted rail with the reason. Caller holds rolloutMu.
func (s *Server) rollbackLocked(ctx context.Context, ro *RolloutStatus, reason string, now time.Time) {
	ro.State = RolloutRolledBack
	ro.Reason = reason
	ro.UpdatedAt = now
	ring := ro.Rings[ro.CurrentRing]
	if _, err := s.store.RecordDeploy(ctx, store.DeployRecord{
		AssignmentID: ro.AssignmentID,
		Target:       ring.Selector,
		ConfigID:     ro.ConfigID,
		Rev:          ro.Rev,
		Mode:         "rollback",
		Actor:        ro.CreatedBy,
		Ring:         ring.Name,
		At:           now,
	}); err != nil {
		s.log.ErrorContext(ctx, "rollout rollback-record failed", "rollout", ro.ID, "err", err)
	}
	// One bus publish: the durable rollback audit row AND the halted SSE rail
	// (rail red + reason) the SPA folds.
	s.bus.publish(ctx, Event{
		Kind: "rollout.rollback", Actor: ro.CreatedBy, Role: "system", Target: ro.Target,
		Detail:    map[string]string{"rollout_id": ro.ID, "ring": ring.Name, "reason": reason},
		Audit:     true,
		Fleet:     true,
		FleetName: EventRollout,
		Payload:   map[string]any{"assignment_id": ro.ID, "pct": rolloutPct(ro), "halted": true, "reason": reason},
	})
}

// tally recomputes a ring's applied/failed device sets from each member's latest
// post-entry report (VAL-DEPLOY progression signal). A device is applied when it
// reports the target rev converged; failed when it reports violations or fails to
// converge on the target rev; otherwise still pending.
func (s *Server) tally(ctx context.Context, ring *RingState, targetRev string) {
	applied := make([]string, 0, len(ring.Members))
	failed := make([]string, 0)
	for _, devID := range ring.Members {
		rep, err := s.store.LatestReport(ctx, devID)
		if err != nil {
			continue // no report yet → pending
		}
		switch classifyReport(rep, targetRev, ring.EnteredAt) {
		case "applied":
			applied = append(applied, devID)
		case "failed":
			failed = append(failed, devID)
		}
	}
	sort.Strings(applied)
	sort.Strings(failed)
	ring.Applied = applied
	ring.Failed = failed
}

// classifyReport judges one device report against the target rev and the ring's
// entry time. A report older than entry is ignored (pending) so a pre-rollout
// convergence never counts. Violations always fail; on-target-but-not-converged
// fails; on-target-converged applies; anything else is still pending.
func classifyReport(rep store.Report, targetRev string, enteredAt time.Time) string {
	if rep.ReceivedAt.Before(enteredAt) {
		return "pending"
	}
	if rep.Reconcile != nil && len(rep.Reconcile.Violations) > 0 {
		return "failed"
	}
	if rep.Rev == targetRev {
		if rep.Reconcile == nil || rep.Reconcile.Converged {
			return "applied"
		}
		return "failed"
	}
	return "pending"
}

// resolveMembers expands a ring selector into the set of device ids it targets:
// "*" = all devices, "team:<id>" = the team, "dev:<id>" = the single device,
// "tag:<t>" = every device carrying the tag, "segment:<id>" = the segment's
// membership (W-SEG's resolvers, VAL-SEG-005). Sorted for deterministic membership.
//
// EVERY selector grammar must be resolvable HERE, because this is what the four-eyes
// chokepoint measures: fleetWideEffect asks what a target actually REACHES, and a
// selector this function cannot expand resolves to the empty set — which reads as
// "reaches nothing" and would wave a whole-fleet tag through on one approver. A new
// grammar therefore lands in this function or it does not land at all.
func (s *Server) resolveMembers(ctx context.Context, selector string) []string {
	if id, ok := strings.CutPrefix(selector, "dev:"); ok {
		return []string{id}
	}
	if tag, ok := strings.CutPrefix(selector, "tag:"); ok {
		return s.resolveTag(ctx, tag)
	}
	if segID, ok := strings.CutPrefix(selector, "segment:"); ok {
		ids, err := s.resolveSegment(ctx, segID)
		if err != nil {
			return nil // unknown/unreadable segment reaches nothing (honest empty)
		}
		return ids
	}
	devs, err := s.store.Devs(ctx)
	if err != nil {
		return nil
	}
	teamID, teamScoped := strings.CutPrefix(selector, "team:")
	out := make([]string, 0, len(devs))
	for _, d := range devs {
		if selector == "*" || (teamScoped && d.TeamID == teamID) {
			out = append(out, d.DevID)
		}
	}
	sort.Strings(out)
	return out
}

// ---- SSE + JSON views ------------------------------------------------------

// rolloutPct is the overall fleet-coverage fill (0..100): applied devices across
// all rings over the total snapshotted membership. Empty membership ⇒ progress
// tracks passed rings so a device-less rollout still completes visibly.
func rolloutPct(ro *RolloutStatus) float64 {
	total, applied := 0, 0
	for _, ring := range ro.Rings {
		total += len(ring.Members)
		applied += len(ring.Applied)
	}
	if total == 0 {
		if len(ro.Rings) == 0 {
			return 0
		}
		passed := 0
		for _, ring := range ro.Rings {
			if ring.State == ringPassed {
				passed++
			}
		}
		return 100 * float64(passed) / float64(len(ro.Rings))
	}
	return 100 * float64(applied) / float64(total)
}

// rolloutRailEvent builds the unified bus event for a rollout ring transition: the
// live SSE rail the SPA folds (VAL-ROLLOUT-003), plus — when detail != nil — a
// durable audit row on the same publish. A completed rollout pins the rail to 100.
// Caller holds rolloutMu (rolloutPct reads ring tallies).
func (s *Server) rolloutRailEvent(ro *RolloutStatus, kind, target string, detail map[string]string) Event {
	pct := rolloutPct(ro)
	if ro.State == RolloutComplete {
		pct = 100
	}
	return Event{
		Kind: kind, Actor: ro.CreatedBy, Role: "system", Target: target, Detail: detail,
		Audit:     detail != nil,
		Fleet:     true,
		FleetName: EventRollout,
		Payload:   map[string]any{"assignment_id": ro.ID, "pct": pct},
	}
}

// rolloutView renders the status JSON: the rollout plus a `progression` block in
// the {kind:"rings", stages:[…]} shape the SPA reads agnostically
// (VAL-ROLLOUT-002) and the live pct. Caller holds rolloutMu.
func (s *Server) rolloutView(ro *RolloutStatus) map[string]any {
	stages := make([]map[string]any, 0, len(ro.Rings))
	rings := make([]map[string]any, 0, len(ro.Rings))
	for _, ring := range ro.Rings {
		pct := 100.0
		if len(ring.Members) > 0 {
			pct = 100 * float64(len(ring.Applied)) / float64(len(ring.Members))
		}
		stages = append(stages, map[string]any{
			"label": ring.Name,
			"pct":   pct,
			"count": len(ring.Members),
		})
		rings = append(rings, ringView(ring))
	}
	return map[string]any{
		"id":            ro.ID,
		"assignment_id": ro.AssignmentID,
		"config_id":     ro.ConfigID,
		"rev":           ro.Rev,
		"target":        ro.Target,
		"state":         ro.State,
		"current_ring":  ro.CurrentRing,
		"reason":        ro.Reason,
		"approval_id":   ro.ApprovalID,
		"created_by":    ro.CreatedBy,
		"created_at":    ro.CreatedAt,
		"updated_at":    ro.UpdatedAt,
		"pct":           rolloutPct(ro),
		"progression":   map[string]any{"kind": "rings", "stages": stages},
		"rings":         rings,
	}
}

// ringView renders a ring with durations as seconds for the JSON surface.
func ringView(ring *RingState) map[string]any {
	return map[string]any{
		"name":              ring.Name,
		"selector":          ring.Selector,
		"state":             ring.State,
		"members":           len(ring.Members),
		"applied":           len(ring.Applied),
		"failed":            len(ring.Failed),
		"dwell_s":           int(ring.Dwell / time.Second),
		"timeout_s":         int(ring.Timeout / time.Second),
		"success_threshold": ring.Success,
		"failure_threshold": ring.Failure,
		"entered_at":        ring.EnteredAt,
	}
}

// newRolloutID mints a rollout id. It reuses the audit random source so ids are
// collision-resistant without a store round-trip.
func newRolloutID() string { return "rollout-" + strings.TrimPrefix(newAuditID(), "aud-") }
