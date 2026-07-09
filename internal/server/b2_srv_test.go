package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tokenomics/internal/store"
)

// revamp B2 server proofs (bind-free ServeHTTP): pagination helper, the admin
// lifecycle API, and the CanTarget team-scoping sweep on admin→dev messaging.

func TestB2_PageSliceAndParams(t *testing.T) {
	items := []int{0, 1, 2, 3, 4}
	// First page of 2.
	page, next := pageSlice(items, 0, 2)
	if len(page) != 2 || page[0] != 0 || next != "2" {
		t.Fatalf("page1 = %v next=%q, want [0 1] \"2\"", page, next)
	}
	// Middle page via the returned cursor.
	page, next = pageSlice(items, 2, 2)
	if len(page) != 2 || page[0] != 2 || next != "4" {
		t.Fatalf("page2 = %v next=%q, want [2 3] \"4\"", page, next)
	}
	// Final partial page → no next cursor.
	page, next = pageSlice(items, 4, 2)
	if len(page) != 1 || page[0] != 4 || next != "" {
		t.Fatalf("page3 = %v next=%q, want [4] \"\"", page, next)
	}
	// Offset past end → empty, non-nil, no cursor.
	page, next = pageSlice(items, 99, 2)
	if page == nil || len(page) != 0 || next != "" {
		t.Fatalf("overshoot = %v next=%q, want [] \"\"", page, next)
	}
	// Forward-tolerant params: bad cursor/limit fall back to defaults.
	r := httptest.NewRequest("GET", "/x?cursor=nonsense&limit=-4", nil)
	off, lim := pageParams(r)
	if off != 0 || lim != defaultPageLimit {
		t.Fatalf("bad params = off %d lim %d, want 0 %d", off, lim, defaultPageLimit)
	}
	// Limit clamps to the ceiling.
	r = httptest.NewRequest("GET", "/x?limit=99999", nil)
	if _, lim = pageParams(r); lim != maxPageLimit {
		t.Fatalf("limit clamp = %d, want %d", lim, maxPageLimit)
	}
}

func newAdminSrv(t *testing.T) (*Server, AdminStore) {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	admins := NewMemAdminStore()
	ctx := context.Background()
	if _, err := admins.BootstrapOwner(ctx, "owner-1", "o@corp.test"); err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	if _, _, err := admins.UpsertAdmin(ctx, "viewer-1", "v@corp.test"); err != nil {
		t.Fatalf("upsert viewer: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Config{Store: fx.Store, Admins: admins, Auth: HeaderAuth, Logger: quiet})
	return srv, admins
}

// doAdmin drives a request as an X-Dev-* principal (HeaderAuth → no cookie, so
// withCSRF is a no-op) and returns the recorder.
func doAdmin(srv *Server, method, path, role, sub, body string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, path, rdr)
	r.Header.Set("X-Dev-Sub", sub)
	r.Header.Set("X-Dev-Role", role)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}

func TestB2_AdminLifecycle(t *testing.T) {
	srv, admins := newAdminSrv(t)
	ctx := context.Background()

	// List: Owner sees both principals.
	w := doAdmin(srv, "GET", "/v1/admins", "Owner", "owner-1", "")
	if w.Code != http.StatusOK {
		t.Fatalf("list = %d, want 200", w.Code)
	}
	var list struct {
		Admins []Admin `json:"admins"`
		Next   string  `json:"next_cursor"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
		t.Fatalf("list body: %v", err)
	}
	if len(list.Admins) != 2 {
		t.Fatalf("admins = %d, want 2", len(list.Admins))
	}

	// Promote the viewer to Admin.
	if w := doAdmin(srv, "POST", "/v1/admins/viewer-1/role", "Owner", "owner-1", `{"role":"Admin"}`); w.Code != http.StatusOK {
		t.Fatalf("promote = %d, want 200 (%s)", w.Code, w.Body.String())
	}
	if a, _ := admins.Admin(ctx, "viewer-1"); a.Role != RoleAdmin {
		t.Fatalf("role after promote = %q, want Admin", a.Role)
	}

	// Assign delegated teams.
	if w := doAdmin(srv, "PUT", "/v1/admins/viewer-1/teams", "Owner", "owner-1", `{"teams":["red","blue"]}`); w.Code != http.StatusOK {
		t.Fatalf("set teams = %d, want 200", w.Code)
	}
	if a, _ := admins.Admin(ctx, "viewer-1"); len(a.Teams) != 2 || a.Teams[0] != "red" {
		t.Fatalf("teams after set = %v, want [red blue]", a.Teams)
	}

	// Unknown role → 400; unknown admin → 404.
	if w := doAdmin(srv, "POST", "/v1/admins/viewer-1/role", "Owner", "owner-1", `{"role":"Wizard"}`); w.Code != http.StatusBadRequest {
		t.Fatalf("bad role = %d, want 400", w.Code)
	}
	if w := doAdmin(srv, "POST", "/v1/admins/ghost/role", "Owner", "owner-1", `{"role":"Admin"}`); w.Code != http.StatusNotFound {
		t.Fatalf("unknown admin = %d, want 404", w.Code)
	}

	// Lockout guard: demoting the only Owner is refused (409).
	if w := doAdmin(srv, "POST", "/v1/admins/owner-1/role", "Owner", "owner-1", `{"role":"Viewer"}`); w.Code != http.StatusConflict {
		t.Fatalf("last-owner demotion = %d, want 409", w.Code)
	}

	// Non-manager (Viewer principal) cannot manage admins.
	if w := doAdmin(srv, "GET", "/v1/admins", "Viewer", "viewer-1", ""); w.Code != http.StatusForbidden {
		t.Fatalf("viewer list = %d, want 403", w.Code)
	}
}

// TestB2_MessageDevTeamScope proves the CanTarget sweep on admin→dev messaging:
// a delegated TeamAdmin may message a dev in a team it administers but NOT a dev
// in another team. Driven through the real cookie-session path (rbacEnv) because
// only it populates Principal.Teams.
func TestB2_MessageDevTeamScope(t *testing.T) {
	e := newRBACEnv(t)
	ctx := context.Background()

	// Two devs in distinct teams.
	if _, err := e.srv.store.CreateDev(ctx, store.Dev{DevID: "dev-red", TeamID: "red", Status: "active"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.srv.store.CreateDev(ctx, store.Dev{DevID: "dev-blue", TeamID: "blue", Status: "active"}); err != nil {
		t.Fatal(err)
	}

	// A TeamAdmin delegated to team "red".
	cookie, csrf := e.loginAs(t, "ta-1", "ta@corp.test")
	if err := e.admins.SetAdminRole(ctx, "ta-1", RoleTeamAdmin); err != nil {
		t.Fatal(err)
	}
	if err := e.admins.SetAdminTeams(ctx, "ta-1", []string{"red"}); err != nil {
		t.Fatal(err)
	}

	send := func(dev string) int {
		req := httptest.NewRequest("POST", "/v1/threads/admin:"+dev, strings.NewReader(`{"body":"hi"}`))
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
		req.Header.Set(csrfHeader, csrf)
		req.Header.Set("Idempotency-Key", "k-"+dev)
		w := httptest.NewRecorder()
		e.srv.ServeHTTP(w, req)
		return w.Code
	}

	// In-team dev → allowed (201 Created).
	if code := send("dev-red"); code != http.StatusCreated {
		t.Fatalf("message in-team dev = %d, want 201", code)
	}
	// Out-of-team dev → forbidden by CanTarget team-scope (403).
	if code := send("dev-blue"); code != http.StatusForbidden {
		t.Fatalf("message out-of-team dev = %d, want 403 (team scope)", code)
	}
}
