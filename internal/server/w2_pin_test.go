package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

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

// TestW2_RevokeDevRouteRegistration_CSRFChain completes the route-registration
// clause of VAL-CSRF-REVOKEDEV-001: beyond the behavioral 403/200 pins above, it
// asserts at the SOURCE level that the POST /v1/devs/{id}/revoke registration in
// routes.go sits inside the withCSRF(withIdempotency(...)) chain (fix 7ba701a;
// dossier: revamp-A1-server-plane.md gap 1, revamp-A3-spa-functional.md G2 —
// both cite the pre-fix bare registration at routes.go:173). A refactor that
// re-registers the route unwrapped fails here even if a test-env behavioral
// difference masked the 403 half.
func TestW2_RevokeDevRouteRegistration_CSRFChain(t *testing.T) {
	src, err := os.ReadFile("routes.go")
	if err != nil {
		t.Fatalf("read routes.go: %v", err)
	}
	var reg string
	for _, line := range strings.Split(string(src), "\n") {
		if strings.Contains(line, `"POST /v1/devs/{id}/revoke"`) {
			reg = line
			break
		}
	}
	if reg == "" {
		t.Fatal(`routes.go no longer registers "POST /v1/devs/{id}/revoke" — route removed or renamed`)
	}
	if !strings.Contains(reg, "s.withCSRF(s.withIdempotency(") {
		t.Fatalf("revoke-dev registration is outside the withCSRF(withIdempotency(...)) chain:\n%s", reg)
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
	downSrv := New(Config{
		Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet,
		Ready: func(context.Context) bool { return false },
	})
	if code, ready := readReady(downSrv); ready {
		t.Fatalf("failing probe healthz = code %d ready=%v, want ready=false", code, ready)
	}
	// Injected passing probe → ready:true (the endpoint honors the probe both ways).
	upSrv := New(Config{
		Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet,
		Ready: func(context.Context) bool { return true },
	})
	if _, ready := readReady(upSrv); !ready {
		t.Fatalf("passing probe healthz ready=false, want true")
	}
}

// TestW2_RateLimitHeadersPresent pins the header half of VAL-RATELIMIT-001: the
// A1-gap#8 fix (8b324d2, completed 617bf29) advertises X-RateLimit-Limit /
// -Remaining / -Reset on the agent + enroll planes so a client self-throttles
// before the 429. Existing SEC017/SEC018 pin the token-bucket 429 but NOT header
// presence — this locks it. (The contract's other clauses — admin-plane coverage,
// fail-closed, headers on the LIMITED response — are pinned by the companion
// tests below; all three landed in 617bf29, ratelimit.go.)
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
		if h.Get("X-RateLimit-Reset") == "" {
			t.Fatalf("%s: X-RateLimit-Reset header absent", name)
		}
	}

	// Agent plane: /v1/desired is an agent route (keyed per X-Dev-ID here).
	agent := doB1(srv, "GET", "/v1/desired", map[string]string{"X-Dev-ID": "dev-alice"}, "", "")
	assertHdrs("agent /v1/desired", agent)

	// Enroll plane: POST /v1/enroll is the pre-cert route (keyed per source IP).
	enrollW := doB1(srv, "POST", "/v1/enroll", nil, "", `{"token":"x","csr":"y"}`)
	assertHdrs("enroll /v1/enroll", enrollW)
}

// TestW2_RateLimitAdminPlaneMetered pins the admin-plane clause of VAL-RATELIMIT-001:
// a cookie-session admin mutation is metered (not unlimited) and 429s past its
// burst. The limiter runs ahead of the per-route CSRF/handler, so it counts the
// request regardless of the downstream status — a compromised session cannot flood
// admin mutations. Headers ride along on every response.
func TestW2_RateLimitAdminPlaneMetered(t *testing.T) {
	srv := newB1Srv(t)
	sid, _, err := srv.sessions.create("admin-1", "a@corp.test", false)
	if err != nil {
		t.Fatal(err)
	}
	admin := map[string]string{"X-Dev-Sub": "admin-1", "X-Dev-Role": "Admin"}

	// Drive burst+1 cookie-session mutations (no CSRF token → each 403s downstream,
	// but the limiter still meters them). The one past DefaultAdminRate.Burst is 429.
	var got429, metered bool
	for i := 0; i <= DefaultAdminRate.Burst; i++ {
		w := doB1(srv, "POST", "/v1/consent", admin, sid, `{"scope":"usage","action":"grant"}`)
		if w.Header().Get("X-RateLimit-Limit") != "" {
			metered = true
		}
		if w.Code == http.StatusTooManyRequests {
			got429 = true
			break
		}
	}
	if !metered {
		t.Fatal("admin mutation carried no X-RateLimit-Limit header — admin plane not metered")
	}
	if !got429 {
		t.Fatalf("admin session never 429'd within burst+1=%d mutations — admin plane unlimited", DefaultAdminRate.Burst+1)
	}

	// A DIFFERENT session is isolated (its own bucket): still served, not 429.
	sid2, _, err := srv.sessions.create("admin-2", "b@corp.test", false)
	if err != nil {
		t.Fatal(err)
	}
	admin2 := map[string]string{"X-Dev-Sub": "admin-2", "X-Dev-Role": "Admin"}
	if w := doB1(srv, "POST", "/v1/consent", admin2, sid2, `{"scope":"usage","action":"grant"}`); w.Code == http.StatusTooManyRequests {
		t.Fatal("second admin session throttled — buckets are not per-session isolated")
	}
}

// TestW2_RateLimitFailsClosedOnSaturation pins the fail-closed clause of
// VAL-RATELIMIT-001 at the limiter unit: when the key map is saturated with ACTIVE
// buckets, a distinct-key newcomer is DENIED (never evict-and-admit a full bucket).
// It self-heals: once elapsed time refills an existing key to full (idle), a
// newcomer is admitted again.
func TestW2_RateLimitFailsClosedOnSaturation(t *testing.T) {
	base := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	nowT := base
	l := newRateLimiter(RateConfig{PerMinute: 60, Burst: 5}, func() time.Time { return nowT })

	// Fill every slot with an ACTIVE bucket (each consumes a token on first allow).
	for i := 0; i < maxRateKeys; i++ {
		if ok, _, _, _ := l.allow(keyN(i)); !ok {
			t.Fatalf("fill %d denied early — bucket map should admit up to maxRateKeys", i)
		}
	}
	// Saturated, all buckets active (last touch = base) → newcomer fails CLOSED.
	if ok, _, _, _ := l.allow("newcomer"); ok {
		t.Fatal("saturated limiter admitted a newcomer — fail-OPEN (must fail closed)")
	}
	// Advance well past the refill window (burst/rate = 5s) so existing keys are now
	// idle → a newcomer reclaims one and is admitted (self-heal, not permanent DoS).
	nowT = base.Add(30 * time.Second)
	if ok, _, _, _ := l.allow("newcomer-2"); !ok {
		t.Fatal("limiter never self-heals after keys go idle — permanent deny")
	}
}

func keyN(i int) string { return "k-" + strconv.Itoa(i) }

// TestW2_RateLimitFailClosed_APISurface pins the fail-closed clause of
// VAL-RATELIMIT-001 at the SERVER surface (the unit above proves the limiter; this
// proves the middleware honors the denial). The limiter-error state is FORCED by
// saturating the key map with active (drained) buckets under a pinned clock — the
// exact condition ratelimit.go:85-89 must deny. A fresh-key agent request must
// then be REJECTED (429), never allowed through (fail-open), and the denial still
// carries the rate-limit headers. Dossier: revamp-A1-server-plane.md gap 8
// (pre-fix fail-open at the old ratelimit.go:33,117).
func TestW2_RateLimitFailClosed_APISurface(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	base := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv := New(Config{
		Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet,
		RateLimit: RateConfig{PerMinute: 60, Burst: 20},
		Now:       func() time.Time { return base },
	})

	// Force the limiter-error state: every slot held by an ACTIVE (fully drained,
	// just-touched) bucket, so no idle key is reclaimable.
	srv.agentLimit.mu.Lock()
	for i := 0; i < maxRateKeys; i++ {
		srv.agentLimit.items[keyN(i)] = &rateBucket{tokens: 0, last: base}
	}
	srv.agentLimit.mu.Unlock()

	// A sanity probe on a healthy limiter first would perturb the forced state;
	// instead prove the route itself works on a second, unsaturated server.
	healthy := New(Config{
		Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet,
		RateLimit: RateConfig{PerMinute: 60, Burst: 20}, Now: func() time.Time { return base },
	})
	if w := doB1(healthy, "GET", "/v1/desired", map[string]string{"X-Dev-ID": "fresh-dev"}, "", ""); w.Code == http.StatusTooManyRequests {
		t.Fatalf("healthy limiter denied the control request (%d) — test premise broken", w.Code)
	}

	// The same request against the saturated limiter must be DENIED, not allowed.
	w := doB1(srv, "GET", "/v1/desired", map[string]string{"X-Dev-ID": "fresh-dev"}, "", "")
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("saturated limiter let the request through (code %d) — FAIL-OPEN; want 429", w.Code)
	}
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("fail-closed 429 missing Retry-After header")
	}
	if w.Header().Get("X-RateLimit-Limit") == "" {
		t.Fatal("fail-closed 429 missing X-RateLimit-Limit header")
	}
}

// TestW2_RateLimitHeadersOnLimitedResponse pins the headers clause of
// VAL-RATELIMIT-001 on the response the contract actually names: a LIMITED (429)
// response. TestW2_RateLimitHeadersPresent proves the headers on allowed
// responses; this drives the enroll bucket past its burst and asserts all three
// X-RateLimit-* headers plus Retry-After ride the 429 itself, with Remaining
// pinned to 0 (a drained bucket must not advertise leftover budget).
func TestW2_RateLimitHeadersOnLimitedResponse(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	base := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	srv := New(Config{
		Store: fx.Store, Auth: HeaderAuth, AgentID: HeaderAgentID, Logger: quiet,
		EnrollLimit: RateConfig{PerMinute: 5, Burst: 5},
		Now:         func() time.Time { return base },
	})

	var limited http.Header
	for i := 0; i < DefaultEnrollRate.Burst+1; i++ {
		w := doB1(srv, "POST", "/v1/enroll", nil, "", `{"token":"x","csr":"y"}`)
		if w.Code == http.StatusTooManyRequests {
			limited = w.Header()
			break
		}
	}
	if limited == nil {
		t.Fatalf("enroll never 429'd within burst+1=%d requests", DefaultEnrollRate.Burst+1)
	}
	for _, h := range []string{"X-RateLimit-Limit", "X-RateLimit-Remaining", "X-RateLimit-Reset", "Retry-After"} {
		if limited.Get(h) == "" {
			t.Fatalf("limited (429) response missing %s header", h)
		}
	}
	if got := limited.Get("X-RateLimit-Remaining"); got != "0" {
		t.Fatalf("limited response X-RateLimit-Remaining = %q, want 0", got)
	}
}
