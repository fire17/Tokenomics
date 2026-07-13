package server

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/store"
)

// configRevView is one flattened, SPA-shaped config-rev list entry. `id` is the
// content-addressed rev hash — globally unique, the DELETE /v1/configs/{id} target
// and the LRU cache key (VAL-CONFIG-003/018). `config_id` is the owning named
// config (the PUT /v1/configs/{config_id}/default target, VAL-CONFIG-004). Policy
// is decoded to an object so the editor binds it directly; a rev that carries only
// a suggestion Rec (a draft) ships an empty policy object rather than null.
type configRevView struct {
	ID           string          `json:"id"`
	ConfigID     string          `json:"config_id"`
	Rev          string          `json:"rev"`
	Name         string          `json:"name"`
	Policy       json.RawMessage `json:"policy"`
	IsOrgDefault bool            `json:"is_org_default"`
	Draft        bool            `json:"draft,omitempty"`
	CreatedBy    string          `json:"created_by,omitempty"`
	CreatedAt    string          `json:"created_at"`
}

// handleListConfigs answers GET /v1/configs — the ConfigList read surface. It
// flattens every named config's immutable rev chain into content-addressed
// entries and marks the single org-default rev so the SPA renders the ★ badge on
// exactly the entry whose id matches `org_default_id` (VAL-CONFIG-001). Requires
// CapReadFleet.
func (s *Server) handleListConfigs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	cfgs, err := s.store.Configs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "config list failed")
		return
	}
	defCID, defRev, ok, _ := s.store.OrgDefault(r.Context())

	// The SPA reads `config_revs`: the flattened, content-addressed rev entries with
	// the policy decoded to an object (the editor binds it directly). `configs` keeps
	// the original nested store.Config shape for the spine SRV-007/008/009 transcripts.
	views := []configRevView{}
	orgDefaultID := ""
	for _, c := range cfgs {
		for _, rv := range c.Revs {
			pol := rv.PolicyJSON
			if len(pol) == 0 {
				pol = []byte("{}")
			}
			views = append(views, configRevView{
				ID:           rv.Rev,
				ConfigID:     c.ID,
				Rev:          rv.Rev,
				Name:         c.Name,
				Policy:       json.RawMessage(pol),
				IsOrgDefault: rv.IsOrgDefault,
				Draft:        rv.Draft,
				CreatedBy:    rv.CreatedBy,
				CreatedAt:    rv.CreatedAt.UTC().Format(time.RFC3339),
			})
			if rv.IsOrgDefault {
				orgDefaultID = rv.Rev
			}
		}
	}

	def := map[string]any{"set": ok}
	if ok {
		def["config_id"] = defCID
		def["rev"] = defRev
	}
	// Page the flattened rev list (VAL-PAGINATION-001) — the unbounded surface here is
	// the per-config rev chain, not the handful of named configs. orgDefaultID is
	// computed over the FULL set above so the ★ badge marker stays correct even when
	// the flagged rev falls outside the requested page.
	off, lim := pageParams(r)
	page, next := pageSlice(views, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{
		"configs":        cfgs,
		"config_revs":    page,
		"next_cursor":    next,
		"org_default":    def,
		"org_default_id": orgDefaultID,
	})
}

// saveConfigReq is the POST /v1/configs body: the policy to save (required) and
// an optional display name.
type saveConfigReq struct {
	Name   string          `json:"name"`
	Policy json.RawMessage `json:"policy"`
}

// handleCreateConfig answers POST /v1/configs — save a policy as a new immutable,
// content-addressed rev, deduping: a byte-identical policy returns the SAME
// content-hash id (200, created=false) rather than a duplicate rev; a differing
// policy returns a distinct id (201, created=true) (VAL-CONFIG-002). Requires
// CapConfigWrite. The policy is validated (parseable) before it is stored.
func (s *Server) handleCreateConfig(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapConfigWrite)
	if !ok {
		return
	}
	var body saveConfigReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if len(body.Policy) == 0 {
		writeError(w, r, http.StatusBadRequest, "policy is required")
		return
	}
	// Reject a policy the engine cannot parse so a malformed doc never becomes a
	// stored rev (the client lints first, this is the server-side backstop).
	if _, err := policy.Parse(body.Policy); err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid policy: "+err.Error())
		return
	}
	rev, created, err := s.store.SaveConfig(r.Context(), body.Name, body.Policy, p.Sub)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "save failed: "+err.Error())
		return
	}
	status := http.StatusOK // dedupe hit
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, r, status, map[string]any{
		"id": rev.Rev, "config_id": rev.ConfigID, "rev": rev.Rev, "created": created,
	})
}

// handleDeleteConfig answers DELETE /v1/configs/{id} — remove the
// content-addressed rev {id} and return 204; a 404 for an unknown rev
// (VAL-CONFIG-003). {id} is the rev hash (never the literal "default", which the
// more-specific singleton clear route owns). Requires CapConfigWrite.
func (s *Server) handleDeleteConfig(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapConfigWrite); !ok {
		return
	}
	id := r.PathValue("id")
	if err := s.store.DeleteConfig(r.Context(), id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, r, http.StatusNotFound, "config rev not found")
			return
		}
		writeError(w, r, http.StatusInternalServerError, "delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// setDefaultReq is the PUT /v1/configs/{id}/default body: the rev to promote.
type setDefaultReq struct {
	Rev string `json:"rev"`
}

// handleSetOrgDefault answers PUT /v1/configs/{id}/default. Setting the org
// default is a fleet-wide change, so it is four-eyes-gated (DESIGN §7, RES-24):
// the call records the initiator's first sign-off and creates a PENDING approval
// — it does NOT take effect until a distinct second approver resolves it. The
// response carries the approval id and 202 Accepted (VAL-SRV-008).
func (s *Server) handleSetOrgDefault(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapSetOrgDefault)
	if !ok {
		return
	}
	configID := r.PathValue("id")
	var body setDefaultReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if body.Rev == "" {
		writeError(w, r, http.StatusBadRequest, "rev is required")
		return
	}
	// Validate the (config,rev) exists before queuing.
	cfg, err := s.store.Config(r.Context(), configID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "config not found")
		return
	}
	if !revExists(cfg, body.Rev) {
		writeError(w, r, http.StatusNotFound, "config rev not found")
		return
	}

	// Fleet-wide-EFFECT gate (VAL-ROLL-010): the org default applies to EVERY
	// device by definition, so this path is the gate's maximal case and queues
	// four-eyes UNCONDITIONALLY (Target "*") — no fleetWideEffect resolution is
	// needed because no scoped variant of this mutation exists.
	appr, err := s.store.CreateApproval(r.Context(), store.Approval{
		Kind:       store.OpOrgDefaultSet,
		Target:     "*",
		ApprovedBy: p.Sub,
		Payload:    map[string]string{"config_id": configID, "rev": body.Rev},
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "approval create failed")
		return
	}
	// No desired-changed nudge here: this only QUEUES a pending four-eyes op. The
	// resolved desired state (and thus the EventDesiredChanged emit) moves only when
	// a distinct approver co-signs in handleApprove.
	writeJSON(w, r, http.StatusAccepted, map[string]any{
		"pending": true, "approval_id": appr.ID, "op": appr.Kind,
	})
}

// handleClearOrgDefault answers DELETE /v1/configs/default — the SINGLETON path
// (there is exactly one org default, so no {id}). It is fleet-wide four-eyes-
// gated identically to set (RES-24, VAL-SRV-009). The rev-scoped shape
// DELETE /v1/configs/{id}/default is intentionally NOT routed → 404.
func (s *Server) handleClearOrgDefault(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapSetOrgDefault)
	if !ok {
		return
	}
	appr, err := s.store.CreateApproval(r.Context(), store.Approval{
		Kind:       store.OpOrgDefaultClear,
		Target:     "*",
		ApprovedBy: p.Sub,
	})
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "approval create failed")
		return
	}
	// As with set, this only QUEUES the op; the desired-changed nudge fires at the
	// four-eyes apply in handleApprove.
	writeJSON(w, r, http.StatusAccepted, map[string]any{
		"pending": true, "approval_id": appr.ID, "op": appr.Kind,
	})
}

// handleRevScopedClearRejected answers DELETE /v1/configs/{id}/default with 404.
// The org default is a singleton, so clearing it uses DELETE /v1/configs/default
// (no {id}); the rev-scoped shape is intentionally not the canonical path
// (VAL-SRV-009).
func (s *Server) handleRevScopedClearRejected(w http.ResponseWriter, r *http.Request) {
	writeError(w, r, http.StatusNotFound, "org default is a singleton; use DELETE /v1/configs/default")
}

// handleListApprovals answers GET /v1/approvals — the pending four-eyes queue
// (fleet-wide deploys, freeze, releases, org-default, rollback, key-rotation).
// Requires CapApprove.
func (s *Server) handleListApprovals(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapApprove); !ok {
		return
	}
	items, err := s.store.PendingApprovals(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "approvals list failed")
		return
	}
	off, lim := pageParams(r)
	page, next := pageSlice(items, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{"approvals": page, "next_cursor": next})
}

// handleApprove answers POST /v1/approvals/{id}/approve. The co-signer must hold
// CapApprove and be DISTINCT from the initiator (approved_by ≠ approved2_by);
// a self-approval is refused with 403. On a distinct approval the underlying op
// takes effect (VAL-SRV-010).
func (s *Server) handleApprove(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapApprove)
	if !ok {
		return
	}
	id := r.PathValue("id")
	appr, err := s.store.ResolveApproval(r.Context(), id, p.Sub, "approve")
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "approval not found")
		return
	case errors.Is(err, store.ErrSelfApproval):
		writeError(w, r, http.StatusForbidden, "four-eyes: a distinct approver is required")
		return
	case errors.Is(err, store.ErrAlreadyResolved):
		writeError(w, r, http.StatusConflict, "approval already resolved")
		return
	case errors.Is(err, store.ErrApprovalExpired):
		writeError(w, r, http.StatusConflict, "approval expired; re-initiate the operation")
		return
	case err != nil:
		writeError(w, r, http.StatusInternalServerError, "approval failed")
		return
	}
	// The co-sign APPLIED the pending op (handleSetOrgDefault/handleClearOrgDefault
	// only QUEUE it; the resolved desired state does not move until here). A
	// promoted/cleared org default changes every device's resolved GET /v1/desired,
	// so this is the client-reachable trigger that emits wire.EventDesiredChanged to
	// each affected agent (RES-16, re-proven by V-SRV-PROTO-*-B).
	if appr.State == "approved" && (appr.Kind == store.OpOrgDefaultSet || appr.Kind == store.OpOrgDefaultClear) {
		s.notifyDesiredChangedFleet(r.Context(), map[string]string{"op": appr.Kind})
	}
	// The emergency freeze is PRODUCED here, on the distinct second co-sign: build +
	// sign the freeze blob and broadcast the `freeze` SSE event to admin and agent
	// streams (VAL-RBAC-004). A single-approver attempt never reaches this branch.
	if appr.State == "approved" && appr.Kind == store.OpFreeze {
		blob, pl := s.issueFreeze(r.Context(), appr)
		s.auditAlert(r, p.Sub, p.Role, "freeze.issued", appr.Target, "ttl_s="+itoa(pl.TTLS))
		writeJSON(w, r, http.StatusOK, map[string]any{"approval": appr, "freeze": blob, "event": pl})
		return
	}
	// A fleet-wide release DEPLOY is APPLIED here, on the distinct second co-sign:
	// the published (already-ROOT-verified) release row is attached to every
	// device's DesiredState (revamp B3, VAL-RBAC-003). A single-approver attempt
	// never reaches this branch.
	if appr.State == "approved" && appr.Kind == store.OpRelease {
		rel, rerr := s.store.Release(r.Context(), appr.Payload["version"])
		if rerr != nil {
			writeError(w, r, http.StatusConflict, "release no longer published")
			return
		}
		target := appr.Payload["target"]
		if target == "" {
			target = appr.Target
		}
		reissued, aerr := s.applyReleasePointer(r.Context(), p.Sub, target, releasePtrOf(rel))
		if aerr != nil {
			writeError(w, r, http.StatusInternalServerError, "release deploy failed")
			return
		}
		writeJSON(w, r, http.StatusOK, map[string]any{"approval": appr, "deployed": true, "reissued": reissued})
		return
	}
	writeJSON(w, r, http.StatusOK, appr)
}

// handleRejectApproval answers POST /v1/approvals/{id}/reject — records the
// rejection, applies no effect. Requires CapApprove.
func (s *Server) handleRejectApproval(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapApprove)
	if !ok {
		return
	}
	id := r.PathValue("id")
	appr, err := s.store.ResolveApproval(r.Context(), id, p.Sub, "reject")
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "approval not found")
		return
	case errors.Is(err, store.ErrAlreadyResolved):
		writeError(w, r, http.StatusConflict, "approval already resolved")
		return
	case err != nil:
		writeError(w, r, http.StatusInternalServerError, "reject failed")
		return
	}
	writeJSON(w, r, http.StatusOK, appr)
}

// handleSuggestionAccept answers POST /v1/suggestions/{id}/accept — spine OWNS
// this write. It writes an org-config-draft server-side (usercatalog.Upsert-
// shaped) from the suggestion's Recommendation and marks the suggestion accepted
// (VAL-SRV-007, RES-19). Requires CapConfigWrite.
func (s *Server) handleSuggestionAccept(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapConfigWrite)
	if !ok {
		return
	}
	id := r.PathValue("id")
	rev, err := s.store.AcceptSuggestion(r.Context(), id, p.Sub)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "suggestion not found")
		return
	case errors.Is(err, store.ErrAlreadyResolved):
		writeError(w, r, http.StatusConflict, "suggestion already resolved")
		return
	case err != nil:
		writeError(w, r, http.StatusInternalServerError, "accept failed")
		return
	}
	// No desired-changed nudge here: accept writes an org-config-DRAFT (Draft: true),
	// not the promoted org default, so no device's resolved GET /v1/desired changes.
	// The nudge fires only when that draft is later made the org default and
	// co-signed (handleApprove → OpOrgDefaultSet).
	writeJSON(w, r, http.StatusCreated, map[string]any{
		"accepted": true, "draft": rev,
	})
}

// handleSuggestionReject answers POST /v1/suggestions/{id}/reject — records the
// rejection and writes NO draft (VAL-SRV-007). Requires CapConfigWrite.
func (s *Server) handleSuggestionReject(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapConfigWrite)
	if !ok {
		return
	}
	id := r.PathValue("id")
	err := s.store.RejectSuggestion(r.Context(), id, p.Sub)
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, r, http.StatusNotFound, "suggestion not found")
		return
	case errors.Is(err, store.ErrAlreadyResolved):
		writeError(w, r, http.StatusConflict, "suggestion already resolved")
		return
	case err != nil:
		writeError(w, r, http.StatusInternalServerError, "reject failed")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"rejected": true})
}

// revExists reports whether cfg carries the given rev.
func revExists(cfg store.Config, rev string) bool {
	for _, rr := range cfg.Revs {
		if rr.Rev == rev {
			return true
		}
	}
	return false
}

// decodeJSON decodes a request body into v, rejecting unknown fields and empty
// bodies. It surfaces the MaxBytesReader overflow so the caller maps it to 413.
func decodeJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return io.EOF
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// writeBodyError maps a body-decode error to the right status: 413 for the
// body-cap overflow, else 400.
func writeBodyError(w http.ResponseWriter, r *http.Request, err error) {
	if isMaxBytesError(err) {
		writeError(w, r, http.StatusRequestEntityTooLarge, "request body exceeds size limit")
		return
	}
	writeError(w, r, http.StatusBadRequest, "invalid request body")
}
