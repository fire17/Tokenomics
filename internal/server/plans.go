package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"tokenomics/internal/core/econ"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/store"
)

// Levers-plan routes (mission-003, VAL-PLAN-001..006). W-PLAN owns this file:
// the DTO shaping (the TS Plan interface — camelCase `createdAt` in epoch-ms),
// owner-scoped CRUD, the per-admin bound, and the plan→config COMPILE bridge
// (VAL-PLAN-005). The store CRUD (store.Plan + Create/Plans/Plan/Update/
// DeletePlan, owner-scoped, ErrNotFound-on-foreign-id) is landed by W-FOUND; the
// routes below are already registered CSRF+idempotency-wrapped in routes.go.
//
// Routes (registered in routes.go; every mutation CSRF+idempotency wrapped):
//   GET    /v1/plans               CapConfigWrite  (caller's plans only)
//   POST   /v1/plans               CapConfigWrite  mutation
//   GET    /v1/plans/{id}          CapConfigWrite  (owner-scoped; foreign id ⇒ 404)
//   PUT    /v1/plans/{id}          CapConfigWrite  mutation
//   DELETE /v1/plans/{id}          CapConfigWrite  mutation
//   POST   /v1/plans/{id}/compile  CapConfigWrite  mutation (writes a config rev)

// maxPlansPerAdmin bounds how many plans one admin may hold (VAL-PLAN-001:
// "BOUNDED per admin — 4xx past the cap"). A plan is a small saved lever stack;
// a runaway client (or a compromised session) must not grow the store without
// limit. The cap is generous for real authoring and keeps the owner-scoped list
// O(1)-bounded. Reached ⇒ 409 (the caller must delete before creating more).
const maxPlansPerAdmin = 100

// notImplemented — the shared 501 stub body W-FOUND left for mission-003's scaffolded
// routes — is DELETED. It existed because a registered route with no handler must answer
// honestly (501, "not implemented yet"), never 404 and never a plausible empty 200. Every
// one of those routes now has a real handler, so the helper has no callers, and the lint
// gate is what told us: an unused stub-body is the build's way of saying the scaffolding
// is finished. Keeping it "for any sibling still landing" would leave a loaded gun for the
// next lane that wants to ship a route without implementing it.

// planReq is the POST/PUT body: the TS Plan shape the SPA persists
// (web2/src/levers/logic.ts:15). `id` and `createdAt` are accepted (so a client
// can round-trip a full Plan object without DisallowUnknownFields rejecting it)
// but are SERVER-AUTHORITATIVE — the id is minted and createdAt stamped by the
// store, never taken from the client.
type planReq struct {
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	Applied   []store.PlanApplied `json:"applied"`
	Sections  []store.PlanSection `json:"sections"`
	CreatedAt int64               `json:"createdAt"`
}

// planDTO is the route response — the TS Plan interface field-for-field
// (VAL-PLAN-001): `createdAt` is epoch-MILLIS (a JS number), and the private
// OwnerSub/UpdatedAt the store carries are NOT exposed.
type planDTO struct {
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	Applied   []store.PlanApplied `json:"applied"`
	Sections  []store.PlanSection `json:"sections"`
	CreatedAt int64               `json:"createdAt"`
}

// toPlanDTO projects a stored plan to the SPA shape. Applied/Sections are
// normalized to non-nil so the JSON is always an array (never null), matching
// the TS `Applied[]`/`Section[]` types.
func toPlanDTO(p store.Plan) planDTO {
	ap := p.Applied
	if ap == nil {
		ap = []store.PlanApplied{}
	}
	sec := p.Sections
	if sec == nil {
		sec = []store.PlanSection{}
	}
	return planDTO{
		ID:        p.ID,
		Name:      p.Name,
		Applied:   ap,
		Sections:  sec,
		CreatedAt: p.CreatedAt.UnixMilli(),
	}
}

// handleListPlans answers GET /v1/plans — the caller's OWN plans only, never
// another admin's (the store read is owner-scoped, VAL-PLAN-003). Paged like
// every other list surface. Requires CapConfigWrite.
func (s *Server) handleListPlans(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapConfigWrite)
	if !ok {
		return
	}
	plans, err := s.store.Plans(r.Context(), p.Sub)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "plan list failed")
		return
	}
	dtos := make([]planDTO, 0, len(plans))
	for _, pl := range plans {
		dtos = append(dtos, toPlanDTO(pl))
	}
	off, lim := pageParams(r)
	page, next := pageSlice(dtos, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{"plans": page, "next_cursor": next})
}

// handleCreatePlan answers POST /v1/plans — persist a plan for the calling admin
// and return it with a server-minted id (VAL-PLAN-001). Bounded per admin
// (VAL-PLAN-001: 4xx past the cap). Requires CapConfigWrite.
func (s *Server) handleCreatePlan(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapConfigWrite)
	if !ok {
		return
	}
	var body planReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		writeError(w, r, http.StatusBadRequest, "name is required")
		return
	}
	// Per-admin bound: reject once the caller is at the cap (they delete to make
	// room). Counted over the caller's OWN plans, so one admin's usage never
	// blocks another's.
	existing, err := s.store.Plans(r.Context(), p.Sub)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "plan list failed")
		return
	}
	if len(existing) >= maxPlansPerAdmin {
		writeError(w, r, http.StatusConflict, fmt.Sprintf("plan limit reached (%d per admin); delete one first", maxPlansPerAdmin))
		return
	}
	pl, err := s.store.CreatePlan(r.Context(), store.Plan{
		OwnerSub: p.Sub,
		Name:     body.Name,
		Applied:  body.Applied,
		Sections: body.Sections,
	})
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "create failed: "+err.Error())
		return
	}
	writeJSON(w, r, http.StatusCreated, toPlanDTO(pl))
}

// handleGetPlan answers GET /v1/plans/{id} — one plan by id, owner-scoped. A
// foreign or absent id is 404 (never 500, never an empty 200) so an id can be
// neither read nor probed across admins (VAL-PLAN-001/003). The Rollouts hub
// resolves ?plan=<id> through this route, so it is load-bearing. CapConfigWrite.
func (s *Server) handleGetPlan(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapConfigWrite)
	if !ok {
		return
	}
	pl, err := s.store.Plan(r.Context(), p.Sub, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "plan not found")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "plan read failed")
		return
	}
	writeJSON(w, r, http.StatusOK, toPlanDTO(pl))
}

// handleUpdatePlan answers PUT /v1/plans/{id} — replace the named plan's
// contents, owner-scoped (a foreign/absent id is 404). CreatedAt is preserved by
// the store. Requires CapConfigWrite.
func (s *Server) handleUpdatePlan(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapConfigWrite)
	if !ok {
		return
	}
	var body planReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if strings.TrimSpace(body.Name) == "" {
		writeError(w, r, http.StatusBadRequest, "name is required")
		return
	}
	pl, err := s.store.UpdatePlan(r.Context(), store.Plan{
		ID:       r.PathValue("id"),
		OwnerSub: p.Sub,
		Name:     body.Name,
		Applied:  body.Applied,
		Sections: body.Sections,
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "plan not found")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "update failed: "+err.Error())
		return
	}
	writeJSON(w, r, http.StatusOK, toPlanDTO(pl))
}

// handleDeletePlan answers DELETE /v1/plans/{id} — remove the caller's plan
// (204), 404 for a foreign/absent id. Requires CapConfigWrite.
func (s *Server) handleDeletePlan(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapConfigWrite)
	if !ok {
		return
	}
	err := s.store.DeletePlan(r.Context(), p.Sub, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "plan not found")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "delete failed")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleCompilePlan answers POST /v1/plans/{id}/compile — THE bridge that lets a
// lever stack become deployable (VAL-PLAN-005). A Plan is NOT a policy config, so
// POST /v1/rollouts (which requires config_id AND rev) cannot take it directly.
// Compile lowers the plan to a real policy.Config, stores it through the existing
// content-addressed SaveConfig path, and returns {config_id, rev} — the exact
// pair POST /v1/rollouts accepts verbatim.
//
// The content address is computed by SaveConfig over the CANONICAL COMPILED-
// CONFIG bytes, and those bytes EMBED the econ-catalog identity (version+hash).
// So the address is deterministic (same plan + same catalog ⇒ same address, via
// the SaveConfig dedupe) AND catalog drift is mechanically visible: a moved Go
// catalog changes the embedded hash ⇒ changes the bytes ⇒ changes the address.
// A stored plan can therefore never silently mean something different after the
// catalog moves underneath it (VAL-PLAN-005). Requires CapConfigWrite.
func (s *Server) handleCompilePlan(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapConfigWrite)
	if !ok {
		return
	}
	pl, err := s.store.Plan(r.Context(), p.Sub, r.PathValue("id"))
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusNotFound, "plan not found")
		return
	}
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "plan read failed")
		return
	}

	catVer, catHash := catalogIdentity()
	polBytes, err := compilePlanBytes(pl, catVer, catHash)
	if err != nil {
		// Invalid plan input (empty stack / unknown method): honest 4xx, NO config
		// row created — SaveConfig is never reached (VAL-PLAN-006).
		writeError(w, r, http.StatusBadRequest, err.Error())
		return
	}
	// Integrity backstop: the compiler must only ever emit a policy the engine can
	// parse. This is a self-check on OUR construction (never a user-input path — an
	// invalid plan already failed above), so a failure here is a server bug (500),
	// not a client error.
	if _, perr := policy.Parse(polBytes); perr != nil {
		writeError(w, r, http.StatusInternalServerError, "compile produced an invalid policy")
		return
	}

	rev, created, err := s.store.SaveConfig(r.Context(), "plan:"+pl.Name, polBytes, p.Sub)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "compile save failed")
		return
	}
	status := http.StatusOK // deterministic re-compile: content-address dedupe hit
	if created {
		status = http.StatusCreated
	}
	writeJSON(w, r, status, map[string]any{
		"config_id": rev.ConfigID,
		"rev":       rev.Rev,
		"created":   created,
	})
}

// ---------------------------------------------------------------------------
// The compile bridge internals (pure, so drift + determinism are unit-provable)
// ---------------------------------------------------------------------------

// errEmptyStack rejects a plan with no applied levers: there is nothing to
// deploy, so compiling it must fail honestly rather than emit a no-op config
// that reports success (VAL-PLAN-006).
var errEmptyStack = errors.New("plan has no applied levers (nothing to compile)")

// compiledConfig is the policy.Config a plan lowers to. It is a valid
// policy.Policy (version + tools, so policy.Parse and the config store accept it)
// EXTENDED with two provenance fields that ride along in the content-addressed
// bytes: `catalog` pins the econ-catalog identity, and `plan` echoes the source
// stack. policy.Parse tolerates the extra keys (they are not policy schema), but
// SaveConfig's canonicalizer keeps every key — so they ARE part of the content
// address. That is what makes the catalog pin mechanical, not a promise.
type compiledConfig struct {
	Version      int                 `json:"version"`
	Organization string              `json:"organization,omitempty"`
	Rev          string              `json:"rev,omitempty"`
	Tools        []policy.ToolPolicy `json:"tools"`
	Catalog      catalogPin          `json:"catalog"`
	Plan         planEcho            `json:"plan"`
}

// catalogPin is the econ-catalog identity embedded in every compiled config. A
// change to the Go catalog (a method added/removed/reweighted) changes Hash,
// hence the compiled bytes, hence the content address (VAL-PLAN-005).
type catalogPin struct {
	Version string `json:"version"`
	Hash    string `json:"hash"`
}

// planEcho is the source lever stack carried in the compiled config so the
// stored config is self-describing (which plan, which levers, which section mix
// produced it) and so two DIFFERENT plans never collide onto one address.
type planEcho struct {
	ID       string              `json:"id"`
	Name     string              `json:"name"`
	Applied  []store.PlanApplied `json:"applied"`
	Sections []store.PlanSection `json:"sections"`
}

// compilePlanBytes lowers a plan to the compiled-config JSON, pinning the given
// catalog identity. It is pure and deterministic: the same (plan, catalog)
// always yields byte-identical output (tools deduped in first-applied order; no
// timestamp or nondeterministic map iteration in the output), so SaveConfig's
// content address is stable across recompiles. catVer/catHash are parameters —
// not read from the global catalog — so the drift behavior is directly unit-
// testable (two hashes ⇒ two addresses) without mutating package state.
//
// It validates the plan the same way the real compile must: an empty applied[]
// or an unknown method id is an error (mapped to 4xx by the handler), returned
// BEFORE any config is produced (VAL-PLAN-006).
func compilePlanBytes(pl store.Plan, catVer, catHash string) ([]byte, error) {
	if len(pl.Applied) == 0 {
		return nil, errEmptyStack
	}
	tools := make([]policy.ToolPolicy, 0, len(pl.Applied))
	seen := make(map[string]bool, len(pl.Applied))
	for _, a := range pl.Applied {
		m, ok := econ.LookupMethod(a.MethodID)
		if !ok {
			return nil, fmt.Errorf("unknown method id %q", a.MethodID)
		}
		if seen[m.ID] {
			continue // the same lever applied to two scopes is one required tool
		}
		seen[m.ID] = true
		tools = append(tools, policy.ToolPolicy{ID: m.ID, State: policy.StateRequired})
	}
	applied := append([]store.PlanApplied{}, pl.Applied...)
	sections := append([]store.PlanSection{}, pl.Sections...)
	cc := compiledConfig{
		Version:      2,
		Organization: pl.Name,
		Rev:          pl.ID,
		Tools:        tools,
		Catalog:      catalogPin{Version: catVer, Hash: catHash},
		Plan:         planEcho{ID: pl.ID, Name: pl.Name, Applied: applied, Sections: sections},
	}
	return json.Marshal(cc)
}

// catalogIdentity is the deterministic identity of the SERVER-SIDE Go econ
// catalog: a version label + a sha256 over the catalog's full content (methods,
// default sections, overlap pairs). It is the value embedded by compile so a
// catalog move is structurally visible in every compiled config's address. The
// hash is stable because json.Marshal sorts map keys (BySection) and the catalog
// slices have a fixed order.
func catalogIdentity() (version, hash string) {
	payload := struct {
		Methods  []econ.Method  `json:"methods"`
		Sections []econ.Section `json:"sections"`
		Overlaps [][2]string    `json:"overlaps"`
	}{
		Methods:  econ.CatalogMethods(),
		Sections: econ.DefaultSections(),
		Overlaps: econ.OverlapPairs(),
	}
	b, _ := json.Marshal(payload)
	sum := sha256.Sum256(b)
	h := hex.EncodeToString(sum[:])
	return "econ-catalog/" + h[:12], h
}
