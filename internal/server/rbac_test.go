package server

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/oidc"
	"tokenomics/internal/store"
)

// rbacEnv is a server wired with the real OIDC-session auth path (no HeaderAuth):
// admins authenticate via cookie sessions, roles come from the AdminStore.
type rbacEnv struct {
	srv    *Server
	fake   *oidc.Fake
	admins AdminStore
	msgs   store.MessageStore
}

func newRBACEnv(t *testing.T) *rbacEnv {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	fake := oidc.NewFake("https://idp.test/authorize")
	admins := NewMemAdminStore()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	// An in-memory encrypted message store so admin↔dev messaging routes are live
	// (nil ⇒ 503). A fixed 32-byte AES key is fine for a test DB.
	msgs, err := store.OpenMessageDB(":memory:", make([]byte, 32))
	if err != nil {
		t.Fatalf("open message db: %v", err)
	}
	t.Cleanup(func() { _ = msgs.Close() })
	srv := New(Config{
		Store:         fx.Store,
		Admins:        admins,
		Messages:      msgs,
		OIDC:          fake,
		AgentID:       HeaderAgentID, // agent nudge stream via X-Dev-ID (no client PKI in tests)
		FreezeSigner:  priv,
		Logger:        quiet,
		LoginRedirect: "/",
	})
	return &rbacEnv{srv: srv, fake: fake, admins: admins, msgs: msgs}
}

// loginAs drives the FULL OIDC Auth-Code+PKCE flow for sub/email and returns the
// session cookie + CSRF token. It is the real login flow, not a shortcut.
func (e *rbacEnv) loginAs(t *testing.T, sub, email string) (cookie, csrf string) {
	t.Helper()
	e.fake.AddUser(sub, email)
	e.fake.SetActiveUser(sub)

	// 1) GET /v1/auth/login → 302 to the IdP authorize URL (state+PKCE challenge).
	rr := httptest.NewRecorder()
	e.srv.ServeHTTP(rr, httptest.NewRequest("GET", "/v1/auth/login", nil))
	if rr.Code != http.StatusFound {
		t.Fatalf("login: status=%d want 302", rr.Code)
	}
	loc, err := url.Parse(rr.Header().Get("Location"))
	if err != nil {
		t.Fatalf("login location: %v", err)
	}
	state := loc.Query().Get("state")
	challenge := loc.Query().Get("code_challenge")
	if state == "" || challenge == "" {
		t.Fatalf("login redirect missing state/challenge: %s", loc)
	}

	// 2) IdP authenticates the user and issues a code bound to the PKCE challenge.
	code, err := e.fake.Authorize(challenge)
	if err != nil {
		t.Fatalf("idp authorize: %v", err)
	}

	// 3) GET /v1/auth/callback?state&code → session cookie + CSRF token.
	req := httptest.NewRequest("GET", "/v1/auth/callback?state="+state+"&code="+code, nil)
	req.Header.Set("Accept", "application/json")
	rr = httptest.NewRecorder()
	e.srv.ServeHTTP(rr, req)
	if rr.Code != http.StatusOK {
		t.Fatalf("callback: status=%d body=%s", rr.Code, rr.Body.String())
	}
	for _, c := range rr.Result().Cookies() {
		if c.Name == sessionCookie {
			cookie = c.Value
		}
	}
	var body struct {
		CSRF string `json:"csrf_token"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &body)
	if cookie == "" || body.CSRF == "" {
		t.Fatalf("callback did not set session/csrf: cookie=%q body=%s", cookie, rr.Body.String())
	}
	return cookie, body.CSRF
}

// do issues a request as a cookie-session admin (optionally with a CSRF token).
func (e *rbacEnv) do(method, path, cookie, csrf, body string) *httptest.ResponseRecorder {
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
	}
	if csrf != "" {
		req.Header.Set(csrfHeader, csrf)
	}
	rr := httptest.NewRecorder()
	e.srv.ServeHTTP(rr, req)
	return rr
}

// VAL-RBAC-009: admin routes require an authenticated OIDC session.
func TestRBAC009_OIDCSessionRequired(t *testing.T) {
	e := newRBACEnv(t)
	// Unauthenticated → 401, never reaches the handler.
	if rr := e.do("GET", "/v1/fleet/versions", "", "", ""); rr.Code != http.StatusUnauthorized {
		t.Fatalf("anon fleet/versions: status=%d want 401", rr.Code)
	}
	// After a valid OIDC login → the route is reached (200).
	cookie, _ := e.loginAs(t, "sub-viewer", "v@corp.test")
	if rr := e.do("GET", "/v1/fleet/versions", cookie, "", ""); rr.Code != http.StatusOK {
		t.Fatalf("authed fleet/versions: status=%d want 200 body=%s", rr.Code, rr.Body.String())
	}
}

// VAL-RBAC-002: a newly-created admin defaults to the least-privilege viewer role.
func TestRBAC002_NewAdminDefaultsViewer(t *testing.T) {
	e := newRBACEnv(t)
	cookie, csrf := e.loginAs(t, "sub-new", "new@corp.test")

	// GET /v1/me reports role=viewer.
	rr := e.do("GET", "/v1/me", cookie, "", "")
	var me struct {
		Role string `json:"role"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &me)
	if me.Role != string(RoleViewer) {
		t.Fatalf("/v1/me role=%q want viewer (body=%s)", me.Role, rr.Body.String())
	}
	// The admins row also reports viewer.
	a, err := e.admins.Admin(context.Background(), "sub-new")
	if err != nil || a.Role != RoleViewer {
		t.Fatalf("admin row role=%v err=%v want viewer", a.Role, err)
	}
	// A mutation is refused until explicit elevation (403, server-side).
	if rr := e.do("POST", "/v1/deploy", cookie, csrf, `{"target":"dev-1"}`); rr.Code != http.StatusForbidden {
		t.Fatalf("viewer deploy: status=%d want 403", rr.Code)
	}
	// Explicitly elevate → the same mutation now succeeds.
	if err := e.admins.SetAdminRole(context.Background(), "sub-new", RoleAdmin); err != nil {
		t.Fatalf("elevate: %v", err)
	}
	if rr := e.do("POST", "/v1/deploy", cookie, csrf, `{"target":"dev-1"}`); rr.Code != http.StatusOK {
		t.Fatalf("elevated deploy: status=%d want 200 body=%s", rr.Code, rr.Body.String())
	}
}

// VAL-RBAC-001: every admin route enforces a server-side capability check — a
// viewer is refused a mutation with 403 regardless of the client, an admin is
// allowed; and each privileged action records the acting role in the audit log.
func TestRBAC001_ServerSideCapabilityCheck(t *testing.T) {
	e := newRBACEnv(t)
	vCookie, vCSRF := e.loginAs(t, "sub-v", "v@corp.test") // viewer
	aCookie, aCSRF := e.loginAs(t, "sub-a", "a@corp.test")
	if err := e.admins.SetAdminRole(context.Background(), "sub-a", RoleAdmin); err != nil {
		t.Fatalf("elevate: %v", err)
	}

	// Viewer → 403 on a config mutation (server-side, not UI-gated).
	if rr := e.do("PUT", "/v1/configs/cfg-baseline/default", vCookie, vCSRF, `{"rev":"x"}`); rr.Code != http.StatusForbidden {
		t.Fatalf("viewer set-default: status=%d want 403 body=%s", rr.Code, rr.Body.String())
	}
	// Admin → allowed past the capability gate (a 4xx here would only be a
	// data-validation error, never 403). We use a scoped deploy for a clean 200.
	if rr := e.do("POST", "/v1/deploy", aCookie, aCSRF, `{"target":"dev-1"}`); rr.Code != http.StatusOK {
		t.Fatalf("admin deploy: status=%d want 200", rr.Code)
	}

	// The audit log recorded the admin's privileged action WITH its role.
	log, _ := e.admins.AuditLog(context.Background())
	found := false
	for _, r := range log {
		if r.Sub == "sub-a" && strings.Contains(r.Action, "/v1/deploy") {
			if r.Role != RoleAdmin {
				t.Fatalf("audit role=%q want Admin", r.Role)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("no audit record for the admin deploy carrying the role; log=%+v", log)
	}
}

// VAL-RBAC-008: admin write requests require a valid CSRF token.
func TestRBAC008_CSRFRequired(t *testing.T) {
	e := newRBACEnv(t)
	cookie, csrf := e.loginAs(t, "sub-a", "a@corp.test")
	_ = e.admins.SetAdminRole(context.Background(), "sub-a", RoleAdmin)

	// Valid session cookie but NO CSRF token → 403.
	if rr := e.do("POST", "/v1/deploy", cookie, "", `{"target":"dev-1"}`); rr.Code != http.StatusForbidden {
		t.Fatalf("no-CSRF mutation: status=%d want 403 body=%s", rr.Code, rr.Body.String())
	}
	// With the correct CSRF token → success.
	if rr := e.do("POST", "/v1/deploy", cookie, csrf, `{"target":"dev-1"}`); rr.Code != http.StatusOK {
		t.Fatalf("CSRF mutation: status=%d want 200", rr.Code)
	}
}

// The cookie-authed, capability-gated enrollment-token admin writes (mint/revoke)
// are state-changing admin mutations and MUST be CSRF-guarded like every other
// admin mutation — a cookie alone must not mint or revoke an enrollment token.
// (Regression: these two routes were previously registered unwrapped, so a
// cookie-authed mint succeeded with no CSRF token; VAL-SPA-REAL-C surfaced it.)
func TestEnrollTokenAdminWritesRequireCSRF(t *testing.T) {
	e := newRBACEnv(t)
	cookie, csrf := e.loginAs(t, "sub-a", "a@corp.test")
	// Minting/revoking enrollment tokens needs CapManageAdmins (Owner-only).
	_ = e.admins.SetAdminRole(context.Background(), "sub-a", RoleOwner)

	// Mint: valid session cookie but NO CSRF token → 403.
	if rr := e.do("POST", "/v1/enroll/token", cookie, "", ""); rr.Code != http.StatusForbidden {
		t.Fatalf("enroll mint without CSRF: status=%d want 403 body=%s", rr.Code, rr.Body.String())
	}
	// Mint: with the correct CSRF token → success (201).
	rr := e.do("POST", "/v1/enroll/token", cookie, csrf, "")
	if rr.Code != http.StatusCreated {
		t.Fatalf("enroll mint with CSRF: status=%d want 201 body=%s", rr.Code, rr.Body.String())
	}
	var minted struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &minted)

	// Revoke: valid session cookie but NO CSRF token → 403.
	if rr := e.do("DELETE", "/v1/enroll/token/"+minted.ID, cookie, "", ""); rr.Code != http.StatusForbidden {
		t.Fatalf("enroll revoke without CSRF: status=%d want 403 body=%s", rr.Code, rr.Body.String())
	}
}

// VAL-RBAC-003: a fleet-wide deploy requires a distinct second approver.
func TestRBAC003_FleetDeployFourEyes(t *testing.T) {
	e := newRBACEnv(t)
	aCookie, aCSRF := e.loginAs(t, "sub-a", "a@corp.test")
	bCookie, bCSRF := e.loginAs(t, "sub-b", "b@corp.test")
	_ = e.admins.SetAdminRole(context.Background(), "sub-a", RoleAdmin)
	_ = e.admins.SetAdminRole(context.Background(), "sub-b", RoleAdmin)

	// One approver submits target="*" → pending, not executed.
	rr := e.do("POST", "/v1/deploy", aCookie, aCSRF, `{"target":"*","version":"1.2.3"}`)
	if rr.Code != http.StatusAccepted {
		t.Fatalf("fleet deploy submit: status=%d want 202 body=%s", rr.Code, rr.Body.String())
	}
	var pend struct {
		ApprovalID string `json:"approval_id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &pend)
	if pend.ApprovalID == "" {
		t.Fatal("no approval id returned")
	}
	// Self-approval (same sub) is rejected.
	if rr := e.do("POST", "/v1/approvals/"+pend.ApprovalID+"/approve", aCookie, aCSRF, ""); rr.Code != http.StatusForbidden {
		t.Fatalf("self-approval: status=%d want 403", rr.Code)
	}
	// A distinct second capable approver → it proceeds.
	if rr := e.do("POST", "/v1/approvals/"+pend.ApprovalID+"/approve", bCookie, bCSRF, ""); rr.Code != http.StatusOK {
		t.Fatalf("cosign: status=%d want 200 body=%s", rr.Code, rr.Body.String())
	}
}

// VAL-RBAC-004: the emergency freeze requires four-eyes; on the second co-sign a
// signed freeze blob is issued and a `freeze` SSE event is broadcast to admin
// AND agent streams.
func TestRBAC004_FreezeFourEyesAndBroadcast(t *testing.T) {
	e := newRBACEnv(t)
	aCookie, aCSRF := e.loginAs(t, "sub-a", "a@corp.test")
	bCookie, bCSRF := e.loginAs(t, "sub-b", "b@corp.test")
	_ = e.admins.SetAdminRole(context.Background(), "sub-a", RoleAdmin)
	_ = e.admins.SetAdminRole(context.Background(), "sub-b", RoleAdmin)

	ts := httptest.NewServer(e.srv.Handler())
	defer ts.Close()

	// Subscribe an admin fleet-events stream and an agent nudge stream.
	adminEvents := subscribeSSE(t, ts.URL+"/v1/fleet/events", map[string]string{"Cookie": sessionCookie + "=" + aCookie})
	agentEvents := subscribeSSE(t, ts.URL+"/v1/nudge", map[string]string{"X-Dev-ID": "dev-agent-1"})
	time.Sleep(100 * time.Millisecond) // let both subscriptions settle

	// One approver submits freeze → pending; no blob, no event yet.
	rr := e.do("POST", "/v1/freeze", aCookie, aCSRF, `{"ttl_s":600,"reason":"incident-42"}`)
	if rr.Code != http.StatusAccepted {
		t.Fatalf("freeze submit: status=%d want 202", rr.Code)
	}
	var pend struct {
		ApprovalID string `json:"approval_id"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &pend)

	// Distinct second approver co-signs → signed blob issued + event broadcast.
	rr = e.do("POST", "/v1/approvals/"+pend.ApprovalID+"/approve", bCookie, bCSRF, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("freeze cosign: status=%d want 200 body=%s", rr.Code, rr.Body.String())
	}
	var out struct {
		Freeze struct {
			ID  string `json:"id"`
			Sig []byte `json:"sig"`
		} `json:"freeze"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	if out.Freeze.ID == "" || len(out.Freeze.Sig) == 0 {
		t.Fatalf("no signed freeze blob in cosign response: %s", rr.Body.String())
	}

	// Both streams observe the freeze event.
	if got := waitForEvent(t, adminEvents, "freeze"); !strings.Contains(got, "incident-42") {
		t.Fatalf("admin stream freeze payload = %q", got)
	}
	if got := waitForEvent(t, agentEvents, "freeze"); !strings.Contains(got, "incident-42") {
		t.Fatalf("agent stream freeze payload = %q", got)
	}
}

// VAL-RBAC-006: break-glass is single-use and loudly audited (with an alert).
func TestRBAC006_BreakGlassSingleUse(t *testing.T) {
	e := newRBACEnv(t)
	hash, err := HashBreakGlass("s3cr3t-break-glass")
	if err != nil {
		t.Fatalf("hash: %v", err)
	}
	if err := e.admins.SetBreakGlass(context.Background(), hash); err != nil {
		t.Fatalf("set break-glass: %v", err)
	}
	var alerted int
	e.srv.alerter = func(AuditRecord) { alerted++ }

	// First use succeeds and grants an emergency admin session.
	rr := e.do("POST", "/v1/auth/break-glass", "", "", `{"credential":"s3cr3t-break-glass"}`)
	if rr.Code != http.StatusOK {
		t.Fatalf("break-glass use 1: status=%d want 200 body=%s", rr.Code, rr.Body.String())
	}
	// An audit record with an alert was emitted.
	log, _ := e.admins.AuditLog(context.Background())
	sawAlert := false
	for _, r := range log {
		if r.Action == "auth.break_glass" && r.Alert {
			sawAlert = true
		}
	}
	if !sawAlert || alerted == 0 {
		t.Fatalf("break-glass did not emit an alerted audit record (alerted=%d log=%+v)", alerted, log)
	}
	// Second use of the SAME credential is refused (single-use).
	if rr := e.do("POST", "/v1/auth/break-glass", "", "", `{"credential":"s3cr3t-break-glass"}`); rr.Code == http.StatusOK {
		t.Fatalf("break-glass use 2: status=%d want a refusal", rr.Code)
	}
}

// VAL-RBAC-007: first-owner bootstrap creates exactly one owner, then refuses.
func TestRBAC007_BootstrapOwnerSingleShot(t *testing.T) {
	admins := NewMemAdminStore()
	a, err := admins.BootstrapOwner(context.Background(), "owner@corp.test", "owner@corp.test")
	if err != nil {
		t.Fatalf("bootstrap 1: %v", err)
	}
	if a.Role != RoleOwner {
		t.Fatalf("bootstrap role=%q want Owner", a.Role)
	}
	// The window is closed: a second bootstrap is refused.
	if _, err := admins.BootstrapOwner(context.Background(), "other@corp.test", ""); err == nil {
		t.Fatal("second bootstrap should be refused (window closed)")
	}
	n, _ := admins.CountAdmins(context.Background())
	if n != 1 {
		t.Fatalf("admin count=%d want exactly 1", n)
	}
}

// VAL-RBAC-005: the 6-role depth is a seam behind the Role/Capability enum; v1
// enforces admin/viewer + four-eyes + the auditor carve-out.
func TestRBAC005_SixRoleSeamPresent(t *testing.T) {
	// The full 6-role enum is present as the seam.
	for _, r := range []Role{RoleOwner, RoleAdmin, RoleTeamAdmin, RoleApprover, RoleAuditor, RoleViewer} {
		if _, ok := roleCaps[r]; !ok {
			t.Fatalf("role %q missing from the seam enum", r)
		}
	}
	// v1 enforcement: viewer is read-only (no write cap), admin can write.
	if (Principal{Role: RoleViewer, Authenticated: true}).Can(CapConfigWrite) {
		t.Fatal("viewer must not hold a write capability")
	}
	if !(Principal{Role: RoleAdmin, Authenticated: true}).Can(CapConfigWrite) {
		t.Fatal("admin must hold config_write")
	}
	// The auditor carve-out: aggregate read but NOT raw skill content.
	if (Principal{Role: RoleAuditor, Authenticated: true}).Can(CapReadSkillContent) {
		t.Fatal("auditor must NOT hold read_skill_content (privacy carve-out)")
	}
}

// VAL-RBAC-005 (team-scoping, GAP-005): CanTarget layers team membership on top
// of the role capability. Owner/Admin keep fleet reach; a TeamAdmin is confined
// to the teams it administers; the "*" wildcard team restores fleet reach; the
// fleet-wide "*" target is never authorized by team membership.
func TestRBAC005_CanTargetTeamScoping(t *testing.T) {
	admin := Principal{Role: RoleAdmin, Authenticated: true}
	if !admin.CanTarget(CapDeploy, "team:team-a") || !admin.CanTarget(CapDeploy, "dev:d1") {
		t.Fatal("org-level Admin must keep fleet reach over any scoped target")
	}

	ta := Principal{Role: RoleTeamAdmin, Teams: []string{"team-a"}, Authenticated: true}
	if !ta.CanTarget(CapDeploy, "team:team-a") {
		t.Fatal("TeamAdmin must be allowed on its own team target")
	}
	if ta.CanTarget(CapDeploy, "team:team-b") {
		t.Fatal("TeamAdmin must be denied on a foreign team target")
	}
	if ta.CanTarget(CapDeploy, "*") {
		t.Fatal("team membership must never authorize the fleet-wide \"*\" target")
	}
	if ta.CanTarget(CapDeploy, "dev:d1") {
		t.Fatal("a team-scoped principal must fail closed on a non-team target")
	}

	wild := Principal{Role: RoleTeamAdmin, Teams: []string{"*"}, Authenticated: true}
	if !wild.CanTarget(CapDeploy, "team:anything") {
		t.Fatal("the \"*\" wildcard team must restore fleet reach")
	}

	// A principal lacking the capability is denied regardless of team scope.
	viewer := Principal{Role: RoleViewer, Teams: []string{"team-a"}, Authenticated: true}
	if viewer.CanTarget(CapDeploy, "team:team-a") {
		t.Fatal("CanTarget must first require the capability")
	}
	// Unauthenticated is denied.
	if (Principal{Role: RoleAdmin}).CanTarget(CapDeploy, "team:team-a") {
		t.Fatal("an unauthenticated principal must never be authorized")
	}
}

// VAL-RBAC-005 (team-scoping, GAP-005), HTTP surface: a delegated TeamAdmin may
// deploy only to a team it administers. A foreign-team target is refused 403; the
// fleet-wide "*" target still routes through the four-eyes gate regardless of the
// principal's teams; an anonymous caller is 401.
func TestRBAC005_TeamScopedDeployEnforced(t *testing.T) {
	e := newRBACEnv(t)
	ctx := context.Background()
	cookie, csrf := e.loginAs(t, "sub-ta", "ta@corp.test")
	if err := e.admins.SetAdminRole(ctx, "sub-ta", RoleTeamAdmin); err != nil {
		t.Fatalf("set role: %v", err)
	}
	if err := e.admins.SetAdminTeams(ctx, "sub-ta", []string{"team-a"}); err != nil {
		t.Fatalf("set teams: %v", err)
	}

	// Own team → allowed (200).
	if rr := e.do("POST", "/v1/deploy", cookie, csrf, `{"target":"team:team-a"}`); rr.Code != http.StatusOK {
		t.Fatalf("own-team deploy: status=%d want 200 body=%s", rr.Code, rr.Body.String())
	}
	// Foreign team → refused past the capability gate (403), NOT a data error.
	if rr := e.do("POST", "/v1/deploy", cookie, csrf, `{"target":"team:team-b"}`); rr.Code != http.StatusForbidden {
		t.Fatalf("foreign-team deploy: status=%d want 403 body=%s", rr.Code, rr.Body.String())
	}
	// Fleet-wide "*" → still the four-eyes pending op (202), never immediate,
	// regardless of team membership. Ordering proof (VAL-RBAC-RATIFY-001): this
	// principal cannot pass CanTarget for "*" (asserted below), so a 202 — rather
	// than the 403 CanTarget would produce — can only come from handleDeploy's
	// target=="*" four-eyes branch being evaluated BEFORE CanTarget (rbac_ops.go).
	if (Principal{Role: RoleTeamAdmin, Teams: []string{"team-a"}}).CanTarget(CapDeploy, "*") {
		t.Fatal(`precondition: team-admin must not CanTarget "*"`)
	}
	rr := e.do("POST", "/v1/deploy", cookie, csrf, `{"target":"*","version":"9.9.9"}`)
	if rr.Code != http.StatusAccepted {
		t.Fatalf("fleet deploy by team-admin: status=%d want 202 (four-eyes) body=%s", rr.Code, rr.Body.String())
	}
	// Anonymous → 401 before any handler logic.
	if rr := e.do("POST", "/v1/deploy", "", "", `{"target":"team:team-a"}`); rr.Code != http.StatusUnauthorized {
		t.Fatalf("anon deploy: status=%d want 401", rr.Code)
	}
}

// ---- SSE test helpers -------------------------------------------------------

type sseReader struct {
	body io.ReadCloser
	sc   *bufio.Scanner
}

func subscribeSSE(t *testing.T, url string, headers map[string]string) *sseReader {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("subscribe %s: %v", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("subscribe %s: status=%d", url, resp.StatusCode)
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	return &sseReader{body: resp.Body, sc: sc}
}

// waitForEvent reads SSE frames until it sees one whose event name matches, then
// returns the following data line. It closes the stream on return.
func waitForEvent(t *testing.T, r *sseReader, event string) string {
	t.Helper()
	defer r.body.Close()
	done := make(chan string, 1)
	go func() {
		var sawEvent bool
		for r.sc.Scan() {
			line := r.sc.Text()
			if strings.HasPrefix(line, "event:") {
				sawEvent = strings.TrimSpace(strings.TrimPrefix(line, "event:")) == event
			}
			if sawEvent && strings.HasPrefix(line, "data:") {
				done <- strings.TrimSpace(strings.TrimPrefix(line, "data:"))
				return
			}
		}
		done <- ""
	}()
	select {
	case d := <-done:
		if d == "" {
			t.Fatalf("stream closed before %q event", event)
		}
		return d
	case <-time.After(3 * time.Second):
		t.Fatalf("timeout waiting for %q event", event)
		return ""
	}
}
