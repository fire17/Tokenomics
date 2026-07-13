package server

import (
	"errors"
	"net/http"
	neturl "net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"tokenomics/internal/oidc"
)

// ---- pending Auth-Code+PKCE state -------------------------------------------

// pendingAuth holds the per-login PKCE verifier + nonce, kept server-side keyed
// by the opaque `state` between GET /v1/auth/login and GET /v1/auth/callback. The
// verifier never leaves the server, so a stolen code is useless (PKCE).
type pendingAuth struct {
	verifier string
	nonce    string
	created  time.Time
}

// pendingAuthTable is the short-lived state store for in-flight logins.
type pendingAuthTable struct {
	mu    sync.Mutex
	byKey map[string]pendingAuth
}

func newPendingAuthTable() *pendingAuthTable {
	return &pendingAuthTable{byKey: map[string]pendingAuth{}}
}

func (t *pendingAuthTable) put(state string, p pendingAuth) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.byKey[state] = p
}

// take removes and returns the pending login for state (single use).
func (t *pendingAuthTable) take(state string) (pendingAuth, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	p, ok := t.byKey[state]
	if ok {
		delete(t.byKey, state)
	}
	return p, ok
}

// ---- SessionAuthenticator (the real SSO path) -------------------------------

// sessionAuthenticate implements the Authenticator seam over OIDC cookie
// sessions. It resolves the session cookie, then looks the principal's Role up
// FRESH from the AdminStore — the role is never taken from the cookie or any
// client input (§7). A missing session or a session whose admin row vanished is
// anonymous (→ 401).
func (s *Server) sessionAuthenticate(r *http.Request) (Principal, bool) {
	if s.sessions == nil || s.admins == nil {
		return Principal{}, false
	}
	sess, ok := s.sessions.fromRequest(r)
	if !ok {
		return Principal{}, false
	}
	admin, err := s.admins.Admin(r.Context(), sess.Sub)
	if err != nil {
		return Principal{}, false
	}
	return Principal{
		Sub:           admin.Sub,
		Email:         admin.Email,
		Role:          admin.Role,
		Teams:         admin.Teams,
		OrgID:         "org",
		Authenticated: true,
	}, true
}

// ---- OIDC login flow (VAL-RBAC-009) -----------------------------------------

// handleAuthLogin begins the OIDC Auth-Code+PKCE login: it mints state/nonce and
// a PKCE verifier, stashes them server-side, and 302-redirects the browser to the
// IdP authorize endpoint. If no OIDC provider is configured it returns 503.
func (s *Server) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		writeError(w, r, http.StatusServiceUnavailable, "SSO not configured")
		return
	}
	state, err := oidc.RandString(24)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "login init failed")
		return
	}
	nonce, err := oidc.RandString(24)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "login init failed")
		return
	}
	verifier, err := oidc.RandString(32)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "login init failed")
		return
	}
	s.pending.put(state, pendingAuth{verifier: verifier, nonce: nonce, created: s.now()})
	authURL := s.oidc.AuthCodeURL(state, nonce, oidc.S256Challenge(verifier))
	// login_hint is a standard OIDC authorize param (RFC-defined) forwarding the
	// identity the operator is signing in as; the dev IdP honors it so a transcript
	// can drive distinct principals. A production IdP interprets or ignores it.
	if hint := r.URL.Query().Get("login_hint"); hint != "" {
		if u, err := neturl.Parse(authURL); err == nil {
			q := u.Query()
			q.Set("login_hint", hint)
			u.RawQuery = q.Encode()
			authURL = u.String()
		}
	}
	http.Redirect(w, r, authURL, http.StatusFound)
}

// handleAuthCallback completes the login: it validates state, exchanges the code
// (PKCE-verified) for identity Claims, upserts the admin (defaulting a NEW admin
// to the least-privilege viewer role, VAL-RBAC-002), establishes a cookie
// session with a fresh CSRF token, audits the login, and redirects to the SPA.
func (s *Server) handleAuthCallback(w http.ResponseWriter, r *http.Request) {
	if s.oidc == nil {
		writeError(w, r, http.StatusServiceUnavailable, "SSO not configured")
		return
	}
	q := r.URL.Query()
	state := q.Get("state")
	code := q.Get("code")
	if state == "" || code == "" {
		writeError(w, r, http.StatusBadRequest, "missing state or code")
		return
	}
	pend, ok := s.pending.take(state)
	if !ok {
		writeError(w, r, http.StatusBadRequest, "unknown or expired login state")
		return
	}
	claims, err := s.oidc.Exchange(r.Context(), code, pend.verifier)
	if err != nil || claims.Sub == "" {
		writeError(w, r, http.StatusUnauthorized, "code exchange failed")
		return
	}

	admin, created, err := s.admins.UpsertAdmin(r.Context(), claims.Sub, claims.Email)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "principal provisioning failed")
		return
	}
	// VAL-ORG-004 (mission-003): a freshly-provisioned admin STARTS at the org's
	// default_role, not the hardcoded least-privilege viewer, when the org set one.
	// UpsertAdmin always creates at viewer; we elevate ONLY on first provision, only
	// to a KNOWN role, and fall back to viewer (logging) on any error — a bad org
	// setting must never block a login. This is the "newly-provisioned admin" bite
	// the org-settings default claims; W-ORG owns VAL-ORG-004, this is its seam.
	if created {
		if settings, serr := s.store.OrgSettings(r.Context()); serr == nil {
			dr := Role(settings.Defaults.DefaultRole)
			if _, known := roleCaps[dr]; known && dr != RoleViewer && dr != admin.Role {
				if aerr := s.admins.SetAdminRole(r.Context(), admin.Sub, dr); aerr == nil {
					admin.Role = dr
				} else {
					s.log.WarnContext(r.Context(), "org default_role apply failed", "err", aerr, "role", dr)
				}
			}
		}
	}
	sid, sess, err := s.sessions.create(admin.Sub, admin.Email, false)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "session create failed")
		return
	}
	setSessionCookie(w, sid)
	action := "auth.login"
	if created {
		action = "auth.login.provisioned"
	}
	s.audit(r, admin.Sub, admin.Role, action, "", "role="+string(admin.Role))

	// A browser login follows the redirect to the SPA; an XHR/curl transcript
	// reads the session cookie + CSRF token from the JSON body instead.
	if wantsJSON(r) {
		writeJSON(w, r, http.StatusOK, map[string]any{
			"sub": admin.Sub, "email": admin.Email, "role": admin.Role,
			"csrf_token": sess.CSRF, "provisioned": created,
		})
		return
	}
	http.Redirect(w, r, s.loginRedirect, http.StatusFound)
}

// handleAuthLogout destroys the session and clears the cookie.
func (s *Server) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		s.sessions.destroy(c.Value)
	}
	clearSessionCookie(w)
	writeJSON(w, r, http.StatusOK, map[string]any{"logged_out": true})
}

// handleMe answers GET /v1/me with the authenticated principal's identity + role
// + its CSRF token (VAL-RBAC-002 assertion surface). An anonymous caller gets 401.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	p := s.principal(r)
	if !p.Authenticated {
		writeError(w, r, http.StatusUnauthorized, "authentication required")
		return
	}
	body := map[string]any{
		"sub": p.Sub, "email": p.Email, "role": p.Role,
		"capabilities": capsOf(p.Role),
	}
	if sess, ok := s.sessions.fromRequest(r); ok {
		body["csrf_token"] = sess.CSRF
		body["break_glass"] = sess.BreakGlass
	}
	writeJSON(w, r, http.StatusOK, body)
}

// ---- break-glass (VAL-RBAC-006) ---------------------------------------------

// breakGlassReq is the POST /v1/auth/break-glass body: the emergency credential.
type breakGlassReq struct {
	Credential string `json:"credential"`
}

// handleBreakGlass authenticates via the single-use argon2id break-glass
// credential. On success it grants an emergency admin session, emits a first-class
// audit record WITH an alert, and returns the session's CSRF token. A second use
// of the same credential is refused (single-use) — as is a bad credential — and
// both refusals are audited (VAL-RBAC-006, ADR-S31).
func (s *Server) handleBreakGlass(w http.ResponseWriter, r *http.Request) {
	if s.admins == nil {
		writeError(w, r, http.StatusServiceUnavailable, "break-glass not configured")
		return
	}
	var body breakGlassReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if body.Credential == "" {
		writeError(w, r, http.StatusBadRequest, "credential required")
		return
	}
	err := s.admins.ConsumeBreakGlass(r.Context(), body.Credential)
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, r, http.StatusServiceUnavailable, "break-glass not configured")
		return
	case errors.Is(err, ErrBreakGlassSpent):
		s.auditAlert(r, "break-glass", RoleAdmin, "auth.break_glass.refused", "", "reused")
		writeError(w, r, http.StatusForbidden, "break-glass credential already used")
		return
	case err != nil:
		s.auditAlert(r, "break-glass", RoleAdmin, "auth.break_glass.refused", "", "mismatch")
		writeError(w, r, http.StatusUnauthorized, "break-glass authentication failed")
		return
	}

	// Emergency principal — provisioned as an admin so it can act, but the identity
	// is the break-glass marker (distinct from any OIDC sub) and its use is loud.
	const bgSub = "break-glass"
	if _, err := s.admins.Admin(r.Context(), bgSub); errors.Is(err, ErrNotFound) {
		if _, _, e := s.admins.UpsertAdmin(r.Context(), bgSub, ""); e != nil {
			s.log.ErrorContext(r.Context(), "break-glass admin provisioning failed", "err", e)
			writeError(w, r, http.StatusInternalServerError, "break-glass admin provisioning failed")
			return
		}
	}
	// Fail closed: never mint an emergency session unless the admin role is
	// actually persisted. A silently-dropped role-set would hand out a session
	// with no privileges (or mask a store fault on a security-critical path).
	if err := s.admins.SetAdminRole(r.Context(), bgSub, RoleAdmin); err != nil {
		s.log.ErrorContext(r.Context(), "break-glass role assignment failed", "err", err)
		writeError(w, r, http.StatusInternalServerError, "break-glass role assignment failed")
		return
	}
	sid, sess, err := s.sessions.create(bgSub, "", true)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "session create failed")
		return
	}
	setSessionCookie(w, sid)
	s.auditAlert(r, bgSub, RoleAdmin, "auth.break_glass", "", "emergency admin access granted")
	writeJSON(w, r, http.StatusOK, map[string]any{
		"emergency": true, "role": RoleAdmin, "csrf_token": sess.CSRF,
	})
}

// ---- CSRF middleware (VAL-RBAC-008) -----------------------------------------

// withCSRF guards a state-changing admin route: when the caller is a cookie
// session (the OIDC/break-glass path) the request MUST carry a matching CSRF
// token or it is refused with 403 — even with a valid session cookie (§3). A
// caller with no session cookie (unauthenticated, or the mTLS/header seams) is
// untouched here; the handler's own require() then enforces auth (→ 401).
func (s *Server) withCSRF(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.sessions != nil {
			if sess, ok := s.sessions.fromRequest(r); ok {
				if !csrfMatches(r, sess) {
					writeError(w, r, http.StatusForbidden, "missing or invalid CSRF token")
					return
				}
			}
		}
		next(w, r)
	}
}

// ---- audit helpers ----------------------------------------------------------

// audit appends an audit record for a privileged action, always recording the
// acting principal's role. Best-effort: a nil AdminStore (legacy seam) no-ops.
func (s *Server) audit(r *http.Request, sub string, role Role, action, target, detail string) {
	s.auditRec(r, AuditRecord{Sub: sub, Role: role, Action: action, Target: target, Detail: detail})
}

// auditAlert appends an audit record flagged for an operator alert and pages the
// Alerter (or logs at WARN when none is wired).
func (s *Server) auditAlert(r *http.Request, sub string, role Role, action, target, detail string) {
	rec := AuditRecord{Sub: sub, Role: role, Action: action, Target: target, Detail: detail, Alert: true}
	stored := s.auditRec(r, rec)
	if s.alerter != nil {
		s.alerter(stored)
		return
	}
	s.log.WarnContext(r.Context(), "ALERT audit event",
		"action", action, "sub", sub, "role", role, "detail", detail,
		"request_id", RequestID(r.Context()))
}

func (s *Server) auditRec(r *http.Request, rec AuditRecord) AuditRecord {
	if s.admins == nil {
		return rec
	}
	stored, err := s.admins.AppendAudit(r.Context(), rec)
	if err != nil {
		s.log.ErrorContext(r.Context(), "audit append failed", "err", err, "action", rec.Action)
		return rec
	}
	return stored
}

// wantsJSON reports whether the caller prefers a JSON response over an HTML
// redirect (an XHR/curl transcript sets Accept: application/json).
func wantsJSON(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept"), "json")
}

// capsOf returns the capability names a role grants, sorted, for /v1/me and the
// seam documentation surface.
func capsOf(role Role) []string {
	out := []string{}
	for c := range roleCaps[role] {
		out = append(out, string(c))
	}
	sort.Strings(out)
	return out
}
