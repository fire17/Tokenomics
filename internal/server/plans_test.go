package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"tokenomics/internal/store"
)

// W-PLAN — server-side Levers plans + the plan→config compile bridge
// (VAL-PLAN-001..006). These drive the REAL handler stack (routing, auth, CSRF,
// idempotency, rate-limit middleware) via ServeHTTP — no handler is called in
// isolation. The live-binary/curl traces are captured separately in the attempt
// report; these are the executable, byte-level proofs.

// planBody is the create/update request in the TS Plan shape.
const semblePonytailPlan = `{"name":"Q3 savings","applied":[{"methodId":"semble","scope":"bar"},{"methodId":"ponytail","scope":"codegen"}],"sections":[{"id":"grepfind","label":"Tool search","weight":0.2}]}`

// --- VAL-PLAN-001: save a plan and get it back, in the SPA's exact shape -------

func TestPlan_CRUD_AndDTOShape(t *testing.T) {
	srv, _ := newAdminSrv(t)

	// POST /v1/plans → 201 with a server-minted id, echoed in the TS Plan shape.
	w := doAdmin(srv, "POST", "/v1/plans", "Admin", "admin-a", semblePonytailPlan)
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d, want 201 (%s)", w.Code, w.Body.String())
	}
	// Field-for-field against the TS interface {id,name,applied,sections,createdAt}.
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(w.Body.Bytes(), &raw); err != nil {
		t.Fatalf("create body: %v", err)
	}
	for _, k := range []string{"id", "name", "applied", "sections", "createdAt"} {
		if _, ok := raw[k]; !ok {
			t.Fatalf("create response missing SPA field %q (body %s)", k, w.Body.String())
		}
	}
	// createdAt is a JS number (epoch-ms), not a string.
	var created struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Applied []struct {
			MethodID string `json:"methodId"`
			Scope    string `json:"scope"`
		} `json:"applied"`
		Sections []struct {
			ID     string  `json:"id"`
			Label  string  `json:"label"`
			Weight float64 `json:"weight"`
		} `json:"sections"`
		CreatedAt int64 `json:"createdAt"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &created); err != nil {
		t.Fatalf("create decode: %v", err)
	}
	if created.ID == "" || created.CreatedAt == 0 {
		t.Fatalf("minted id/createdAt missing: id=%q createdAt=%d", created.ID, created.CreatedAt)
	}
	if len(created.Applied) != 2 || created.Applied[0].MethodID != "semble" || created.Applied[0].Scope != "bar" {
		t.Fatalf("applied not echoed: %+v", created.Applied)
	}
	if len(created.Sections) != 1 || created.Sections[0].ID != "grepfind" || created.Sections[0].Weight != 0.2 {
		t.Fatalf("sections not echoed: %+v", created.Sections)
	}

	// GET /v1/plans lists the caller's plans.
	w = doAdmin(srv, "GET", "/v1/plans", "Admin", "admin-a", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d, want 200", w.Code)
	}
	var list struct {
		Plans []planDTO `json:"plans"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("list decode: %v", err)
	}
	if len(list.Plans) != 1 || list.Plans[0].ID != created.ID {
		t.Fatalf("list = %+v, want the one created plan", list.Plans)
	}

	// GET /v1/plans/{id} returns it by id (load-bearing for ?plan=<id>).
	w = doAdmin(srv, "GET", "/v1/plans/"+created.ID, "Admin", "admin-a", "")
	if w.Code != http.StatusOK {
		t.Fatalf("get-by-id = %d, want 200", w.Code)
	}

	// Unknown id → 404 with the error envelope (NOT 500, NOT an empty 200).
	w = doAdmin(srv, "GET", "/v1/plans/plan-nope", "Admin", "admin-a", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("unknown id = %d, want 404", w.Code)
	}
	assertErrorEnvelope(t, w, "not_found")

	// PUT updates; DELETE removes (204); a second GET is 404.
	upd := `{"name":"renamed","applied":[{"methodId":"semble","scope":"bar"}],"sections":[]}`
	if w = doAdmin(srv, "PUT", "/v1/plans/"+created.ID, "Admin", "admin-a", upd); w.Code != http.StatusOK {
		t.Fatalf("update = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	if w = doAdmin(srv, "DELETE", "/v1/plans/"+created.ID, "Admin", "admin-a", ""); w.Code != http.StatusNoContent {
		t.Fatalf("delete = %d, want 204", w.Code)
	}
	if w = doAdmin(srv, "GET", "/v1/plans/"+created.ID, "Admin", "admin-a", ""); w.Code != http.StatusNotFound {
		t.Fatalf("get after delete = %d, want 404", w.Code)
	}
}

// TestPlan_PerAdminCap proves the per-admin bound (VAL-PLAN-001: 4xx past the
// cap) — the (maxPlansPerAdmin+1)th create is refused with a 4xx and the store
// is not grown past the cap.
func TestPlan_PerAdminCap(t *testing.T) {
	srv, _ := newAdminSrv(t)
	for i := 0; i < maxPlansPerAdmin; i++ {
		if w := doAdmin(srv, "POST", "/v1/plans", "Admin", "admin-a", `{"name":"p"}`); w.Code != http.StatusCreated {
			t.Fatalf("create #%d = %d, want 201", i, w.Code)
		}
	}
	w := doAdmin(srv, "POST", "/v1/plans", "Admin", "admin-a", `{"name":"over"}`)
	if w.Code < 400 || w.Code >= 500 {
		t.Fatalf("create past cap = %d, want a 4xx", w.Code)
	}
	// A DIFFERENT admin is unaffected by A's cap.
	if w := doAdmin(srv, "POST", "/v1/plans", "Admin", "admin-b", `{"name":"mine"}`); w.Code != http.StatusCreated {
		t.Fatalf("other admin create = %d, want 201 (cap is per-admin)", w.Code)
	}
}

// --- VAL-PLAN-002: plan mutation obeys the platform mutation contract ----------

func TestPlan_MutationContract_CSRF_Idempotency_RateHeaders(t *testing.T) {
	e := newRBACEnv(t)
	ctx := context.Background()
	cookie, csrf := e.loginAs(t, "boss-1", "boss@corp.test")
	if err := e.admins.SetAdminRole(ctx, "boss-1", RoleOwner); err != nil {
		t.Fatal(err)
	}

	// Cookie WITHOUT the CSRF token → 403 (blocked before the handler runs).
	if rr := e.do("POST", "/v1/plans", cookie, "", semblePonytailPlan); rr.Code != http.StatusForbidden {
		t.Fatalf("create sans CSRF = %d, want 403", rr.Code)
	}
	// PUT/DELETE are equally CSRF-guarded.
	if rr := e.do("PUT", "/v1/plans/plan-x", cookie, "", semblePonytailPlan); rr.Code != http.StatusForbidden {
		t.Fatalf("put sans CSRF = %d, want 403", rr.Code)
	}
	if rr := e.do("DELETE", "/v1/plans/plan-x", cookie, "", ""); rr.Code != http.StatusForbidden {
		t.Fatalf("delete sans CSRF = %d, want 403", rr.Code)
	}

	// With the CSRF token → 201, and the rate-limit budget is advertised.
	rr := e.do("POST", "/v1/plans", cookie, csrf, semblePonytailPlan)
	if rr.Code != http.StatusCreated {
		t.Fatalf("create w/ CSRF = %d, want 201 (%s)", rr.Code, rr.Body.String())
	}
	for _, h := range []string{"X-RateLimit-Limit", "X-RateLimit-Remaining"} {
		if rr.Header().Get(h) == "" {
			t.Fatalf("%s header absent on plan mutation", h)
		}
	}

	// A replayed Idempotency-Key returns the CACHED first response and creates no
	// second plan. Drive the header directly (e.do does not set it).
	idem := func(key string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/v1/plans", strings.NewReader(semblePonytailPlan))
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		req.Header.Set(csrfHeader, csrf)
		req.Header.Set(idemHeader, key)
		w := httptest.NewRecorder()
		e.srv.ServeHTTP(w, req)
		return w
	}
	first := idem("plan-key-1")
	if first.Code != http.StatusCreated {
		t.Fatalf("idem first = %d, want 201", first.Code)
	}
	replay := idem("plan-key-1")
	if replay.Code != http.StatusCreated {
		t.Fatalf("idem replay = %d, want 201 (cached)", replay.Code)
	}
	if replay.Header().Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay missing Idempotency-Replayed header")
	}
	if replay.Body.String() != first.Body.String() {
		t.Fatalf("replay body differs from cached first:\n first=%s\n replay=%s", first.Body.String(), replay.Body.String())
	}
	// Exactly one plan was created by the replayed key (plus the CSRF-happy one above = 2).
	plans, _ := e.srv.store.Plans(ctx, "boss-1")
	if len(plans) != 2 {
		t.Fatalf("plans after idempotent replay = %d, want 2 (side effect ran once)", len(plans))
	}
}

// --- VAL-PLAN-003: plans are private to their owner, capability-gated ----------

func TestPlan_OwnerIsolation_AndCapGate(t *testing.T) {
	// Anonymous → 401; a Viewer (no CapConfigWrite) → 403 — both on the real auth path.
	e := newRBACEnv(t)
	if rr := e.do("GET", "/v1/plans", "", "", ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("anon list = %d, want 401", rr.Code)
	}
	vCookie, vCSRF := e.loginAs(t, "viewer-1", "v@corp.test") // defaults Viewer
	if rr := e.do("GET", "/v1/plans", vCookie, "", ""); rr.Code != http.StatusForbidden {
		t.Fatalf("viewer list = %d, want 403 (no CapConfigWrite)", rr.Code)
	}
	if rr := e.do("POST", "/v1/plans", vCookie, vCSRF, semblePonytailPlan); rr.Code != http.StatusForbidden {
		t.Fatalf("viewer create = %d, want 403", rr.Code)
	}

	// Cross-admin: A's plan id is invisible to B (404 on read/update/delete, never
	// the body), and B's list excludes it.
	srv, _ := newAdminSrv(t)
	w := doAdmin(srv, "POST", "/v1/plans", "Admin", "admin-a", semblePonytailPlan)
	if w.Code != http.StatusCreated {
		t.Fatalf("A create = %d, want 201", w.Code)
	}
	var a planDTO
	_ = json.Unmarshal(w.Body.Bytes(), &a)

	for _, m := range []string{"GET", "PUT", "DELETE"} {
		body := ""
		if m == "PUT" {
			body = semblePonytailPlan
		}
		w := doAdmin(srv, m, "/v1/plans/"+a.ID, "Admin", "admin-b", body)
		if w.Code != http.StatusNotFound {
			t.Fatalf("B %s A's plan = %d, want 404 (no cross-admin leak)", m, w.Code)
		}
		if strings.Contains(w.Body.String(), a.Name) || strings.Contains(w.Body.String(), "semble") {
			t.Fatalf("B %s leaked A's plan contents: %s", m, w.Body.String())
		}
	}
	// B's list is empty — A's id never enumerated.
	w = doAdmin(srv, "GET", "/v1/plans", "Admin", "admin-b", "")
	var bl struct {
		Plans []planDTO `json:"plans"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &bl)
	if len(bl.Plans) != 0 {
		t.Fatalf("B sees %d plans, want 0", len(bl.Plans))
	}
}

// --- VAL-PLAN-004: plans survive a store snapshot round trip -------------------

func TestPlan_PersistRoundTrip(t *testing.T) {
	ctx := context.Background()
	m, err := store.NewWithKey(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	want, err := m.CreatePlan(ctx, store.Plan{
		OwnerSub: "admin-a",
		Name:     "durable",
		Applied:  []store.PlanApplied{{MethodID: "semble", Scope: "bar"}},
		Sections: []store.PlanSection{{ID: "grepfind", Label: "Tool search", Weight: 0.2}},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Export → import into a fresh store (the persistedState round trip).
	blob, err := m.MarshalSnapshot()
	if err != nil {
		t.Fatalf("marshal snapshot: %v", err)
	}
	m2, err := store.NewWithKey(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	if err := m2.LoadSnapshotBytes(blob); err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	got, err := m2.Plan(ctx, "admin-a", want.ID)
	if err != nil {
		t.Fatalf("plan after reload: %v", err)
	}
	// Byte-identical: compare the serialized forms (the persisted representation),
	// not the in-memory values — a freshly-created time.Time carries a monotonic
	// clock reading that serialization strips, so raw DeepEqual on the structs
	// would flag an equal instant as unequal.
	wantJSON, _ := json.Marshal(want)
	gotJSON, _ := json.Marshal(got)
	if !reflect.DeepEqual(wantJSON, gotJSON) {
		t.Fatalf("plan not byte-identical after round trip:\n want=%s\n got =%s", wantJSON, gotJSON)
	}
	// Owner scoping survives too: a foreign sub cannot read it.
	if _, err := m2.Plan(ctx, "admin-b", want.ID); err == nil {
		t.Fatalf("foreign sub read the plan after reload — owner scope lost")
	}
}

// --- VAL-PLAN-005: compile → deployable config, deterministic + catalog-pinned -

func TestPlan_Compile_BridgeClosesAndIsDeterministic(t *testing.T) {
	srv, _ := newAdminSrv(t)

	// Baseline config count (compile must ADD exactly one, then dedupe).
	baseConfigs := configRevCount(t, srv)

	w := doAdmin(srv, "POST", "/v1/plans", "Owner", "owner-1", semblePonytailPlan)
	if w.Code != http.StatusCreated {
		t.Fatalf("create = %d, want 201", w.Code)
	}
	var pl planDTO
	_ = json.Unmarshal(w.Body.Bytes(), &pl)

	// Compile → {config_id, rev}, created=true the first time.
	w = doAdmin(srv, "POST", "/v1/plans/"+pl.ID+"/compile", "Owner", "owner-1", "")
	if w.Code != http.StatusCreated {
		t.Fatalf("compile = %d, want 201 (%s)", w.Code, w.Body.String())
	}
	var c1 struct {
		ConfigID string `json:"config_id"`
		Rev      string `json:"rev"`
		Created  bool   `json:"created"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &c1); err != nil {
		t.Fatalf("compile body: %v", err)
	}
	if c1.ConfigID == "" || c1.Rev == "" || !c1.Created {
		t.Fatalf("compile result = %+v, want non-empty config_id/rev, created=true", c1)
	}

	// GET /v1/configs shows the compiled config, and its policy EMBEDS the live
	// catalog hash (the mechanical pin).
	_, catHash := catalogIdentity()
	if pol := configPolicyForRev(t, srv, c1.Rev); pol == nil {
		t.Fatalf("compiled config rev %s absent from GET /v1/configs", c1.Rev)
	} else {
		var embedded struct {
			Catalog struct {
				Hash string `json:"hash"`
			} `json:"catalog"`
			Plan struct {
				ID string `json:"id"`
			} `json:"plan"`
		}
		if err := json.Unmarshal(pol, &embedded); err != nil {
			t.Fatalf("decode compiled policy: %v (%s)", err, pol)
		}
		if embedded.Catalog.Hash != catHash {
			t.Fatalf("embedded catalog hash = %q, want live %q", embedded.Catalog.Hash, catHash)
		}
		if embedded.Plan.ID != pl.ID {
			t.Fatalf("embedded plan id = %q, want %q", embedded.Plan.ID, pl.ID)
		}
	}

	// THE BRIDGE: the exact {config_id, rev} pair is accepted VERBATIM by POST
	// /v1/rollouts (a scoped target starts immediately at ring0).
	rolloutBody := `{"config_id":"` + c1.ConfigID + `","rev":"` + c1.Rev + `","target":"team:red"}`
	w = doAdmin(srv, "POST", "/v1/rollouts", "Owner", "owner-1", rolloutBody)
	if w.Code != http.StatusCreated {
		t.Fatalf("rollout from compiled pair = %d, want 201 (%s)", w.Code, w.Body.String())
	}
	if !strings.Contains(w.Body.String(), c1.Rev) {
		t.Fatalf("rollout view does not carry the compiled rev: %s", w.Body.String())
	}

	// DETERMINISM: a second compile of the UNCHANGED plan against the UNCHANGED
	// catalog returns the IDENTICAL address (content-address dedupe, created=false).
	w = doAdmin(srv, "POST", "/v1/plans/"+pl.ID+"/compile", "Owner", "owner-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("recompile = %d, want 200 (dedupe hit)", w.Code)
	}
	var c2 struct {
		ConfigID string `json:"config_id"`
		Rev      string `json:"rev"`
		Created  bool   `json:"created"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &c2)
	if c2.Rev != c1.Rev || c2.ConfigID != c1.ConfigID || c2.Created {
		t.Fatalf("recompile = %+v, want identical address to %+v with created=false", c2, c1)
	}
	// Exactly one config row was added across BOTH compiles.
	if got := configRevCount(t, srv) - baseConfigs; got != 1 {
		t.Fatalf("compile added %d config revs, want exactly 1", got)
	}
}

// TestPlan_Compile_CatalogDriftChangesAddress proves the pin MECHANICALLY: the
// same plan compiled under two different catalog identities lands two different
// content addresses through the real SaveConfig path, while the same identity
// twice dedupes to one. This is what makes "changed catalog ⇒ new address" true
// by construction, not by promise (VAL-PLAN-005).
func TestPlan_Compile_CatalogDriftChangesAddress(t *testing.T) {
	ctx := context.Background()
	m, err := store.NewWithKey(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	pl := store.Plan{
		ID:      "plan-1",
		Name:    "x",
		Applied: []store.PlanApplied{{MethodID: "semble", Scope: "bar"}},
	}

	polA, err := compilePlanBytes(pl, "econ-catalog/aaaa", "HASH_A")
	if err != nil {
		t.Fatal(err)
	}
	polB, err := compilePlanBytes(pl, "econ-catalog/bbbb", "HASH_B")
	if err != nil {
		t.Fatal(err)
	}
	revA, createdA, err := m.SaveConfig(ctx, "a", polA, "owner-1")
	if err != nil || !createdA {
		t.Fatalf("save A: rev=%v created=%v err=%v", revA, createdA, err)
	}
	revB, _, err := m.SaveConfig(ctx, "b", polB, "owner-1")
	if err != nil {
		t.Fatal(err)
	}
	if revA.Rev == revB.Rev {
		t.Fatalf("catalog drift did NOT change the content address (%s) — silent-drift failure", revA.Rev)
	}
	// Same identity twice → identical bytes → dedupe to the same address.
	polA2, _ := compilePlanBytes(pl, "econ-catalog/aaaa", "HASH_A")
	revA2, created2, err := m.SaveConfig(ctx, "a2", polA2, "owner-1")
	if err != nil {
		t.Fatal(err)
	}
	if created2 || revA2.Rev != revA.Rev {
		t.Fatalf("same catalog recompile = %s created=%v, want dedupe to %s", revA2.Rev, created2, revA.Rev)
	}
}

// --- VAL-PLAN-006: compiling an invalid plan fails honestly --------------------

func TestPlan_Compile_HonestFailure(t *testing.T) {
	srv, _ := newAdminSrv(t)

	// Empty applied[] → 4xx, error envelope, NO config row created.
	base := configRevCount(t, srv)
	w := doAdmin(srv, "POST", "/v1/plans", "Owner", "owner-1", `{"name":"empty","applied":[],"sections":[]}`)
	if w.Code != http.StatusCreated {
		t.Fatalf("create empty plan = %d, want 201", w.Code)
	}
	var empty planDTO
	_ = json.Unmarshal(w.Body.Bytes(), &empty)
	w = doAdmin(srv, "POST", "/v1/plans/"+empty.ID+"/compile", "Owner", "owner-1", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("compile empty stack = %d, want 400 (%s)", w.Code, w.Body.String())
	}
	assertErrorEnvelope(t, w, "bad_request")

	// Unknown method id → 4xx, error envelope, NO config row created.
	w = doAdmin(srv, "POST", "/v1/plans", "Owner", "owner-1", `{"name":"bad","applied":[{"methodId":"does-not-exist","scope":"bar"}],"sections":[]}`)
	var bad planDTO
	_ = json.Unmarshal(w.Body.Bytes(), &bad)
	w = doAdmin(srv, "POST", "/v1/plans/"+bad.ID+"/compile", "Owner", "owner-1", "")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("compile unknown method = %d, want 400 (%s)", w.Code, w.Body.String())
	}
	assertErrorEnvelope(t, w, "bad_request")
	if !strings.Contains(w.Body.String(), "does-not-exist") {
		t.Fatalf("unknown-method error should name the id: %s", w.Body.String())
	}

	// Never a 500, and no config row was created by either failed compile.
	if got := configRevCount(t, srv); got != base {
		t.Fatalf("failed compiles created %d config revs, want 0", got-base)
	}
}

// --- helpers ------------------------------------------------------------------

func assertErrorEnvelope(t *testing.T, w *httptest.ResponseRecorder, wantCode string) {
	t.Helper()
	var env struct {
		Error     string `json:"error"`
		Message   string `json:"message"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
		t.Fatalf("error body not the {error,message,request_id} envelope: %v (%s)", err, w.Body.String())
	}
	if env.Error != wantCode || env.Message == "" {
		t.Fatalf("error envelope = %+v, want error=%q with a message", env, wantCode)
	}
}

// configRevCount returns how many content-addressed config revs GET /v1/configs
// currently exposes.
func configRevCount(t *testing.T, srv *Server) int {
	t.Helper()
	w := doAdmin(srv, "GET", "/v1/configs", "Owner", "owner-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("configs list = %d, want 200", w.Code)
	}
	var body struct {
		ConfigRevs []configRevView `json:"config_revs"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("configs decode: %v", err)
	}
	return len(body.ConfigRevs)
}

// configPolicyForRev fetches the decoded policy JSON of a specific rev, or nil.
func configPolicyForRev(t *testing.T, srv *Server, rev string) json.RawMessage {
	t.Helper()
	w := doAdmin(srv, "GET", "/v1/configs", "Owner", "owner-1", "")
	var body struct {
		ConfigRevs []configRevView `json:"config_revs"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	for _, cr := range body.ConfigRevs {
		if cr.Rev == rev {
			return cr.Policy
		}
	}
	return nil
}
