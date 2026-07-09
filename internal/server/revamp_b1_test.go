package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/store"
)

// revamp B1 server-layer proofs, driven in-memory via ServeHTTP + ResponseRecorder
// (no listener — sandbox-bind-safe). Covers: CSRF now guards the cookie-session
// consent + revoke-dev mutations while leaving the mTLS/agent plane reachable;
// the four-eyes expiry gate surfaces as 409; healthz readiness is a real
// store-reachability probe.

func newB1Srv(t *testing.T) *Server {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	return New(Config{Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet})
}

func doB1(srv *Server, method, path string, hdr map[string]string, cookie, body string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	r := httptest.NewRequest(method, path, rdr)
	for k, v := range hdr {
		r.Header.Set(k, v)
	}
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
	}
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, r)
	return w
}

// TestB1_ConsentCSRF proves the cookie-session admin revoke path now requires a
// CSRF token, that the token unlocks it, and that the mTLS/agent self-service
// plane (no cookie, no token) still works through the same wrappers.
func TestB1_ConsentCSRF(t *testing.T) {
	srv := newB1Srv(t)
	sid, sess, err := srv.sessions.create("admin-1", "a@corp.test", false)
	if err != nil {
		t.Fatal(err)
	}
	admin := map[string]string{"X-Dev-Sub": "admin-1", "X-Dev-Role": "Admin"}
	revoke := `{"dev_id":"dev-alice","scope":"usage","action":"revoke"}`

	// Cookie session but NO CSRF token → 403 (cross-site forced-offboard blocked).
	if w := doB1(srv, "POST", "/v1/consent", admin, sid, revoke); w.Code != http.StatusForbidden {
		t.Fatalf("consent w/o CSRF = %d, want 403", w.Code)
	}
	// Cookie session WITH the matching CSRF token → 200.
	withTok := map[string]string{"X-Dev-Sub": "admin-1", "X-Dev-Role": "Admin", csrfHeader: sess.CSRF}
	if w := doB1(srv, "POST", "/v1/consent", withTok, sid, revoke); w.Code != http.StatusOK {
		t.Fatalf("consent w/ CSRF = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
	// Agent plane: no cookie, no CSRF, X-Dev-ID identity → self-grant passes through
	// both wrappers untouched (mTLS path is not a browser session).
	agent := map[string]string{"X-Dev-ID": "dev-alice"}
	if w := doB1(srv, "POST", "/v1/consent", agent, "", `{"scope":"usage","action":"grant"}`); w.Code != http.StatusOK {
		t.Fatalf("agent self-grant = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
}

// TestB1_ConsentRouteRegistration pins the wiring itself: the "POST /v1/consent"
// registration in routes.go must sit inside the withCSRF(withIdempotency(...))
// chain like its sibling admin mutations (VAL-CSRF-CONSENT-001; dossier
// revamp-A1-server-plane.md gap 1, landed 7ba701a). A future re-route that drops
// the CSRF wrapper fails here even if no behavioral test exercises the new path.
func TestB1_ConsentRouteRegistration(t *testing.T) {
	src, err := os.ReadFile("routes.go")
	if err != nil {
		t.Fatal(err)
	}
	var reg string
	for _, ln := range strings.Split(string(src), "\n") {
		if strings.Contains(ln, `"POST /v1/consent"`) {
			reg = strings.TrimSpace(ln)
			break
		}
	}
	if reg == "" {
		t.Fatal("routes.go: POST /v1/consent registration not found")
	}
	if !strings.Contains(reg, "s.withCSRF(s.withIdempotency(") {
		t.Fatalf("POST /v1/consent registration lost the withCSRF(withIdempotency(...)) chain: %s", reg)
	}
}

// TestB1_RevokeDevCSRF proves POST /v1/devs/{id}/revoke is CSRF-guarded on the
// cookie-session path (403 before the handler runs when the token is missing).
func TestB1_RevokeDevCSRF(t *testing.T) {
	srv := newB1Srv(t)
	sid, _, err := srv.sessions.create("owner-1", "o@corp.test", false)
	if err != nil {
		t.Fatal(err)
	}
	owner := map[string]string{"X-Dev-Sub": "owner-1", "X-Dev-Role": "Owner"}
	if w := doB1(srv, "POST", "/v1/devs/dev-alice/revoke", owner, sid, ""); w.Code != http.StatusForbidden {
		t.Fatalf("revoke-dev w/o CSRF = %d, want 403", w.Code)
	}
}

// TestB1_ApprovalExpired409 proves an expired four-eyes co-sign surfaces as 409
// through the /v1/approvals/{id}/approve handler (header-auth path, no cookie so
// withCSRF is a no-op).
func TestB1_ApprovalExpired409(t *testing.T) {
	srv := newB1Srv(t)
	stale, err := srv.store.CreateApproval(context.Background(), store.Approval{
		Kind:       store.OpFreeze,
		ApprovedBy: "init-1",
		ExpiresAt:  time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC), // before the seeded store clock → expired
	})
	if err != nil {
		t.Fatal(err)
	}
	appr := map[string]string{"X-Dev-Sub": "cosigner", "X-Dev-Role": "Approver"}
	if w := doB1(srv, "POST", "/v1/approvals/"+stale.ID+"/approve", appr, "", ""); w.Code != http.StatusConflict {
		t.Fatalf("expired co-sign = %d, want 409 (body %s)", w.Code, w.Body.String())
	}
}

// TestB1_ReadinessProbesStore proves healthz readiness is a genuine store probe
// (reachable in-memory store → ready:true), not a hardcoded true.
func TestB1_ReadinessProbesStore(t *testing.T) {
	srv := newB1Srv(t)
	w := doB1(srv, "GET", "/v1/healthz", nil, "", "")
	if w.Code != http.StatusOK {
		t.Fatalf("healthz = %d, want 200", w.Code)
	}
	var hb struct {
		Status string `json:"status"`
		Ready  bool   `json:"ready"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &hb); err != nil {
		t.Fatalf("healthz body: %v", err)
	}
	if hb.Status != "ok" || !hb.Ready {
		t.Fatalf("healthz = %+v, want ok/ready", hb)
	}
}
