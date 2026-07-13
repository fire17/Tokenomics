package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"tokenomics/internal/store"
)

// Tags / segments / bulk-action routes (mission-003, VAL-SEG-001..007).
// W-FLEET-SCOPE owns these handlers; the store substrate (Dev.Tags + SetDevTags,
// store.Segment CRUD with the closed SegmentMatch grammar) is landed in
// internal/store/segments.go. This lane owns write-time predicate validation +
// per-org bounds (VAL-SEG-003), the resolveTag/resolveSegment resolver funcs
// W-ROLL calls (the VAL-SEG-005 boundary), and the per-device-authorized bulk
// routes (VAL-SEG-006). The /v1/fleet ?team=/?tag=/?segment= filters live in
// fleetlist.go (same lane).
//
// ⚠️ Bulk sets route their resolved dev_id[] through the SINGLE s.fleetWideEffect
// gate (fleetwide.go): a full-roster bulk set parks pending behind a distinct
// second approver (VAL-ROLL-010). This lane does NOT re-derive that rule — it
// only proves bulk routes THROUGH it.

const (
	// maxTagsPerDev / maxTagLen bound a device's admin-set tag set so a chatty
	// writer cannot grow the store unboundedly (VAL-SEG-003 bounds).
	maxTagsPerDev = 32
	maxTagLen     = 64
	// maxSegments bounds the org-wide stored segment count; maxSegmentClauses bounds
	// a single predicate's tag-clause size. Exceeding either is a 4xx, never
	// unbounded store growth (VAL-SEG-003).
	maxSegments       = 200
	maxSegmentClauses = 32
	// maxBulkDevs bounds one bulk request's explicit dev_id[] (VAL-SEG-006).
	maxBulkDevs = 1000
)

// knownDevStatuses is the CLOSED status vocabulary a segment predicate may match
// on, so an unparseable/meaningless status is rejected at WRITE time rather than
// discovered at evaluation (VAL-SEG-003). It mirrors the lifecycle statuses the
// fleet actually carries (enroll → active; heartbeat gap → stale; offboard →
// revoked; deprovision → deprovisioned).
var knownDevStatuses = map[string]bool{
	"active":        true,
	"stale":         true,
	"revoked":       true,
	"deprovisioned": true,
}

// setTagsBody is the PUT /v1/devs/{id}/tags body — a full replacement tag set.
type setTagsBody struct {
	Tags []string `json:"tags"`
}

// segmentBody is the create/update segment request body.
type segmentBody struct {
	Name  string             `json:"name"`
	Match store.SegmentMatch `json:"match"`
}

// segmentView is the wire shape of a stored segment.
type segmentView struct {
	ID        string             `json:"id"`
	Name      string             `json:"name"`
	Match     store.SegmentMatch `json:"match"`
	CreatedBy string             `json:"created_by,omitempty"`
	CreatedAt string             `json:"created_at"`
}

// bulkBody is the POST /v1/fleet/bulk/{deploy,revoke} body: an explicit dev set.
type bulkBody struct {
	DevIDs  []string `json:"dev_id"`
	Version string   `json:"version,omitempty"`
	Reason  string   `json:"reason,omitempty"`
}

// bulkResult is one device's outcome in a bulk action — a per-device result, not
// a silent partial apply and not an opaque all-or-nothing 403 (VAL-SEG-006).
type bulkResult struct {
	DevID  string `json:"dev_id"`
	OK     bool   `json:"ok"`
	Status string `json:"status"` // "applied" | "forbidden" | "not_found" | "error"
	Reason string `json:"reason,omitempty"`
}

// ---- Device tags (VAL-SEG-001) ---------------------------------------------

func (s *Server) handleSetDevTags(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	devID := r.PathValue("id")
	var body setTagsBody
	if err := decodeJSON(r, &body); err != nil {
		// A non-string element / oversized body fails the typed decode here → 400/413
		// rather than being stored (VAL-SEG-001 malformed-input clause).
		writeBodyError(w, r, err)
		return
	}
	tags, err := cleanStrList(body.Tags, maxTagsPerDev)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	dev, err := s.store.Dev(r.Context(), devID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "device not found")
		return
	}
	// Same team-scope guard as a device move: a team-scoped admin manages only the
	// tags of devices in a team it administers (fleet-scope passes). Tags feed
	// segment predicates and rollout selectors, so tagging a foreign device would
	// otherwise be a back-door into another team's targeting.
	if !p.CanTarget(CapDeploy, devTeamTarget(dev)) {
		writeError(w, r, http.StatusForbidden, "cannot tag a device outside your team scope")
		return
	}
	if err := s.store.SetDevTags(r.Context(), devID, tags); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "device not found")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "tag update failed")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"dev_id": devID, "tags": tags})
}

// ---- Dynamic segments (VAL-SEG-003/004) ------------------------------------

func (s *Server) handleListSegments(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	segs, err := s.store.Segments(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "segment list failed")
		return
	}
	views := make([]segmentView, 0, len(segs))
	for _, sg := range segs {
		views = append(views, segToView(sg))
	}
	off, lim := pageParams(r)
	page, next := pageSlice(views, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{"segments": page, "next_cursor": next})
}

func (s *Server) handleCreateSegment(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	var body segmentBody
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, r, http.StatusBadRequest, "segment name is required")
		return
	}
	match, err := validateSegmentMatch(body.Match)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	// Per-org bound (VAL-SEG-003): cap the stored segment count so the predicate
	// store cannot grow without limit.
	existing, err := s.store.Segments(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "segment list failed")
		return
	}
	if len(existing) >= maxSegments {
		writeError(w, r, http.StatusBadRequest, fmt.Sprintf("segment limit reached (max %d)", maxSegments))
		return
	}
	seg, err := s.store.CreateSegment(r.Context(), store.Segment{Name: name, Match: match, CreatedBy: p.Sub})
	if err != nil {
		writeError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, r, http.StatusCreated, segToView(seg))
}

func (s *Server) handleGetSegment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	seg, err := s.store.Segment(r.Context(), r.PathValue("id"))
	if err != nil {
		s.writeStoreError(w, r, err, "segment not found")
		return
	}
	writeJSON(w, r, http.StatusOK, segToView(seg))
}

func (s *Server) handleUpdateSegment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	id := r.PathValue("id")
	var body segmentBody
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		writeError(w, r, http.StatusBadRequest, "segment name is required")
		return
	}
	match, err := validateSegmentMatch(body.Match)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	seg, err := s.store.UpdateSegment(r.Context(), store.Segment{ID: id, Name: name, Match: match})
	if err != nil {
		s.writeStoreError(w, r, err, "segment not found")
		return
	}
	writeJSON(w, r, http.StatusOK, segToView(seg))
}

func (s *Server) handleDeleteSegment(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapDeploy); !ok {
		return
	}
	id := r.PathValue("id")
	// Deleting a segment referenced by a live rollout "seg:<id>" selector is NOT a
	// crash: the store just drops the row; the selector then resolves empty and
	// W-ROLL's ring fails closed with a recorded reason (VAL-SEG-003 dangling clause).
	if err := s.store.DeleteSegment(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "segment not found")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "segment delete failed")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true, "id": id})
}

// ---- Resolver funcs W-ROLL calls (VAL-SEG-005 boundary) --------------------

// resolveTag returns the ids of devices carrying tag, sorted (the fleet is already
// dev_id-sorted). W-ROLL calls this to expand a `tag:<t>` ring selector. An unknown
// tag yields an empty set (honest empty, never a surprise fleet).
func (s *Server) resolveTag(ctx context.Context, tag string) []string {
	devs, err := s.store.Devs(ctx)
	if err != nil {
		return nil
	}
	out := make([]string, 0, len(devs))
	for _, d := range devs {
		if devHasTag(d, tag) {
			out = append(out, d.DevID)
		}
	}
	return out
}

// resolveSegment returns the ids of devices matching the stored segment's
// predicate, evaluated against LIVE device state (VAL-SEG-004: membership is
// dynamic, not a snapshot). W-ROLL calls this to expand a `seg:<id>` ring
// selector. An unknown segment id returns ErrNotFound so a dangling selector
// fails closed WITH a reason rather than resolving to a surprise set
// (VAL-SEG-003 dangling clause).
func (s *Server) resolveSegment(ctx context.Context, id string) ([]string, error) {
	seg, err := s.store.Segment(ctx, id)
	if err != nil {
		return nil, err
	}
	devs, err := s.store.Devs(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(devs))
	for _, d := range devs {
		if seg.Match.Matches(d) {
			out = append(out, d.DevID)
		}
	}
	return out, nil
}

// ---- Bulk fleet actions (VAL-SEG-006) --------------------------------------

func (s *Server) handleBulkDeploy(w http.ResponseWriter, r *http.Request) {
	s.bulkAction(w, r, "deploy")
}

func (s *Server) handleBulkRevoke(w http.ResponseWriter, r *http.Request) {
	s.bulkAction(w, r, "revoke")
}

// bulkAction runs a bulk deploy/revoke over an explicit dev_id[] (VAL-SEG-006):
// each device is authorized INDIVIDUALLY through CanTarget, a partial failure
// yields a PER-DEVICE result (never a silent partial apply, never an opaque 403),
// and refused devices are genuinely untouched. The AUTHORIZED subset is routed
// through the single s.fleetWideEffect gate: a bulk set that resolves to the whole
// fleet parks pending behind a distinct second approver (VAL-ROLL-010), applying
// nothing until co-signed.
func (s *Server) bulkAction(w http.ResponseWriter, r *http.Request, action string) {
	p, ok := s.require(w, r, CapDeploy)
	if !ok {
		return
	}
	var body bulkBody
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	ids := dedupeStrings(body.DevIDs)
	if len(ids) == 0 {
		writeError(w, r, http.StatusBadRequest, "dev_id[] is required")
		return
	}
	if len(ids) > maxBulkDevs {
		writeError(w, r, http.StatusBadRequest, fmt.Sprintf("too many devices (max %d)", maxBulkDevs))
		return
	}
	ctx := r.Context()

	// Classify each requested id: not_found / forbidden / authorized. Forbidden and
	// not-found devices collect a per-device result and are NEVER touched.
	results := make([]bulkResult, 0, len(ids))
	authorized := make([]string, 0, len(ids))
	for _, id := range ids {
		dev, err := s.store.Dev(ctx, id)
		if err != nil {
			results = append(results, bulkResult{DevID: id, Status: "not_found", Reason: "device not found"})
			continue
		}
		if !p.CanTarget(CapDeploy, devTeamTarget(dev)) {
			results = append(results, bulkResult{DevID: id, Status: "forbidden", Reason: "outside your team scope"})
			continue
		}
		authorized = append(authorized, id)
	}
	sort.Strings(authorized)

	// Fleet-wide-EFFECT gate (VAL-ROLL-010, the single chokepoint). A bulk set whose
	// authorized member set covers the whole addressable fleet is the same
	// blast-radius op as "*" and parks pending behind a distinct second approver —
	// nothing is applied until co-signed.
	if len(authorized) > 0 && s.fleetWideEffect(ctx, authorized) {
		appr, err := s.store.CreateApproval(ctx, store.Approval{
			Kind:       store.OpDeploy,
			Target:     "*",
			ApprovedBy: p.Sub,
			Payload:    map[string]string{"bulk": action, "version": body.Version, "count": itoa(len(authorized))},
		})
		if err != nil {
			writeError(w, r, http.StatusInternalServerError, "approval create failed")
			return
		}
		writeJSON(w, r, http.StatusAccepted, map[string]any{
			"pending": true, "approval_id": appr.ID, "op": appr.Kind, "action": action,
			"note": fleetWideNote, "authorized": authorized, "results": sortResults(results),
		})
		return
	}

	// Apply per authorized device — a REAL, observable, durable effect: revoke
	// flips the device status (visible on the fleet row); deploy records a
	// deploy-history row (visible in GET /v1/deploys).
	for _, id := range authorized {
		var err error
		switch action {
		case "revoke":
			err = s.store.SetDevStatus(ctx, id, "revoked")
		case "deploy":
			_, err = s.store.RecordDeploy(ctx, store.DeployRecord{
				Target: "dev:" + id, Rev: body.Version, Mode: "manual", Actor: p.Sub,
			})
		}
		if err != nil {
			results = append(results, bulkResult{DevID: id, Status: "error", Reason: "apply failed"})
			continue
		}
		results = append(results, bulkResult{DevID: id, OK: true, Status: "applied"})
	}
	results = sortResults(results)
	applied := 0
	for _, res := range results {
		if res.OK {
			applied++
		}
	}
	writeJSON(w, r, http.StatusOK, map[string]any{
		"action": action, "applied": applied, "results": results,
	})
}

// ---- helpers ---------------------------------------------------------------

// devHasTag reports whether d carries tag.
func devHasTag(d store.Dev, tag string) bool {
	for _, t := range d.Tags {
		if t == tag {
			return true
		}
	}
	return false
}

// segToView projects a stored segment onto the wire shape.
func segToView(sg store.Segment) segmentView {
	return segmentView{
		ID:        sg.ID,
		Name:      sg.Name,
		Match:     sg.Match,
		CreatedBy: sg.CreatedBy,
		CreatedAt: sg.CreatedAt.UTC().Format("2006-01-02T15:04:05Z07:00"),
	}
}

// validateSegmentMatch normalizes and bounds a segment predicate at WRITE time
// (VAL-SEG-003): the grammar is CLOSED (the four SegmentMatch fields), each tag
// clause is trimmed/deduped/bounded, an unknown status is rejected, and an
// all-empty (everything) predicate is refused. Nothing invalid can be discovered
// only at evaluation time.
func validateSegmentMatch(m store.SegmentMatch) (store.SegmentMatch, error) {
	all, err := cleanStrList(m.TagsAll, maxSegmentClauses)
	if err != nil {
		return store.SegmentMatch{}, fmt.Errorf("tags_all: %w", err)
	}
	any, err := cleanStrList(m.TagsAny, maxSegmentClauses)
	if err != nil {
		return store.SegmentMatch{}, fmt.Errorf("tags_any: %w", err)
	}
	if len(all)+len(any) > maxSegmentClauses {
		return store.SegmentMatch{}, fmt.Errorf("too many tag clauses (max %d)", maxSegmentClauses)
	}
	team := strings.TrimSpace(m.TeamID)
	if len(team) > maxTagLen {
		return store.SegmentMatch{}, errors.New("team_id too long")
	}
	status := strings.TrimSpace(m.Status)
	if status != "" && !knownDevStatuses[status] {
		return store.SegmentMatch{}, fmt.Errorf("unknown status %q", status)
	}
	out := store.SegmentMatch{TagsAll: all, TagsAny: any, TeamID: team, Status: status}
	if out.Empty() {
		return store.SegmentMatch{}, errors.New("segment predicate must have at least one clause")
	}
	return out, nil
}

// cleanStrList trims, rejects-empty, bounds length, dedupes, and count-bounds a
// user string list (tags on a device, tag clauses in a predicate). Deterministic
// order is preserved (first-seen).
func cleanStrList(list []string, maxCount int) ([]string, error) {
	if len(list) > maxCount {
		return nil, fmt.Errorf("too many entries (max %d)", maxCount)
	}
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, t := range list {
		t = strings.TrimSpace(t)
		if t == "" {
			return nil, errors.New("entries must be non-empty strings")
		}
		if len(t) > maxTagLen {
			return nil, fmt.Errorf("entry too long (max %d)", maxTagLen)
		}
		if seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out, nil
}

// dedupeStrings trims + dedupes an id list, dropping empties, preserving order.
func dedupeStrings(list []string) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, s := range list {
		s = strings.TrimSpace(s)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// sortResults orders bulk results by dev_id for a stable transcript.
func sortResults(results []bulkResult) []bulkResult {
	sort.Slice(results, func(i, j int) bool { return results[i].DevID < results[j].DevID })
	return results
}
