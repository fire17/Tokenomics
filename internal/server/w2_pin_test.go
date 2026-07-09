package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"testing"

	"tokenomics/internal/store"
)

// W2 regression-lock pins (mission-002 wave W2). These strengthen the landed
// B1/B2 fixes on their FAILURE/POSITIVE sides where the existing B1 suite only
// pinned one direction. All bind-free (ServeHTTP + ResponseRecorder), no sleeps.

// TestW2_RevokeDevCSRF_TokenUnlocks completes VAL-CSRF-REVOKEDEV-001: the B1
// suite (TestB1_RevokeDevCSRF) pins the 403-without-token half; this pins that a
// VALID CSRF token unlocks the same cookie-session offboard (200), so the guard
// can never silently harden into a permanent 403 (which would also "pass" a
// one-sided test). Fix: withCSRF(withIdempotency(handleRevokeDev)), 7ba701a.
func TestW2_RevokeDevCSRF_TokenUnlocks(t *testing.T) {
	srv := newB1Srv(t)
	sid, sess, err := srv.sessions.create("owner-1", "o@corp.test", false)
	if err != nil {
		t.Fatal(err)
	}
	owner := map[string]string{"X-Dev-Sub": "owner-1", "X-Dev-Role": "Owner"}

	// No token → blocked before the handler runs (the cross-site vector).
	if w := doB1(srv, "POST", "/v1/devs/dev-alice/revoke", owner, sid, ""); w.Code != http.StatusForbidden {
		t.Fatalf("revoke w/o CSRF = %d, want 403", w.Code)
	}
	// Matching token → the offboard actually runs and reports 200.
	withTok := map[string]string{"X-Dev-Sub": "owner-1", "X-Dev-Role": "Owner", csrfHeader: sess.CSRF}
	w := doB1(srv, "POST", "/v1/devs/dev-alice/revoke", withTok, sid, "")
	if w.Code != http.StatusOK {
		t.Fatalf("revoke w/ CSRF = %d, want 200 (body %s)", w.Code, w.Body.String())
	}
}

// TestW2_ReadinessNotReadyWhenProbeFails completes VAL-HEALTHZ-READY-001: the B1
// suite pins the ready:true store-probe path; this pins the OTHER half — a failing
// probe must report ready:false (never a fake-true). Together they lock that the
// endpoint reflects the probe rather than a hardcoded constant. server.go:178.
func TestW2_ReadinessNotReadyWhenProbeFails(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))

	readReady := func(srv *Server) (int, bool) {
		w := doB1(srv, "GET", "/v1/healthz", nil, "", "")
		var hb struct {
			Ready bool `json:"ready"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &hb); err != nil {
			t.Fatalf("healthz body: %v", err)
		}
		return w.Code, hb.Ready
	}

	// Injected failing probe → ready:false.
	downSrv := New(Config{Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet,
		Ready: func(context.Context) bool { return false }})
	if code, ready := readReady(downSrv); ready {
		t.Fatalf("failing probe healthz = code %d ready=%v, want ready=false", code, ready)
	}
	// Injected passing probe → ready:true (the endpoint honors the probe both ways).
	upSrv := New(Config{Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet,
		Ready: func(context.Context) bool { return true }})
	if _, ready := readReady(upSrv); !ready {
		t.Fatalf("passing probe healthz ready=false, want true")
	}
}

// TestW2_RateLimitHeadersPresent pins the landed half of VAL-RATELIMIT-001: the
// A1-gap#8 fix (8b324d2) advertises X-RateLimit-Limit / X-RateLimit-Remaining on
// the agent + enroll planes so a client self-throttles before the 429. Existing
// SEC017/SEC018 pin the token-bucket 429 but NOT header presence — this locks it.
//
// SCOPE NOTE (honest): VAL-RATELIMIT-001 also asserts admin-plane coverage, a
// reset header, and fail-closed-on-limiter-error. The landed code does NOT do
// those (ratelimit.go: admin routes untouched; only Limit/Remaining set; disabled
// + key-evict paths fail OPEN). Those clauses are UNLANDED, not regressions —
// escalated to team-lead; this test pins only what shipped.
func TestW2_RateLimitHeadersPresent(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Config{
		Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet,
		RateLimit:   RateConfig{PerMinute: 60, Burst: 20},
		EnrollLimit: RateConfig{PerMinute: 5, Burst: 5},
	})

	assertHdrs := func(name string, w interface{ Header() http.Header }) {
		h := w.Header()
		if h.Get("X-RateLimit-Limit") == "" {
			t.Fatalf("%s: X-RateLimit-Limit header absent", name)
		}
		if h.Get("X-RateLimit-Remaining") == "" {
			t.Fatalf("%s: X-RateLimit-Remaining header absent", name)
		}
	}

	// Agent plane: /v1/desired is an agent route (keyed per X-Dev-ID here).
	agent := doB1(srv, "GET", "/v1/desired", map[string]string{"X-Dev-ID": "dev-alice"}, "", "")
	assertHdrs("agent /v1/desired", agent)

	// Enroll plane: POST /v1/enroll is the pre-cert route (keyed per source IP).
	enrollW := doB1(srv, "POST", "/v1/enroll", nil, "", `{"token":"x","csr":"y"}`)
	assertHdrs("enroll /v1/enroll", enrollW)
}
