package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"sync"
	"time"
)

// sessionCookie is the admin session cookie name. It is HttpOnly + Secure +
// SameSite=Lax: the browser sends it on top-level admin navigations but a
// cross-site POST still needs the CSRF token (VAL-RBAC-008).
const sessionCookie = "tokd_session"

// csrfHeader is the double-submit CSRF token header admin mutations must carry.
const csrfHeader = "X-CSRF-Token"

// sessionTTL bounds a session's lifetime.
const sessionTTL = 12 * time.Hour

// session is one authenticated admin's server-side session. Sub is the OIDC
// subject (role is looked up fresh from the AdminStore on every request, never
// cached here — so an elevation/demotion takes effect immediately). CSRF is the
// per-session token a state-changing request must echo. BreakGlass marks an
// emergency session established via the break-glass path (audited distinctly).
type session struct {
	Sub        string
	Email      string
	CSRF       string
	BreakGlass bool
	Expires    time.Time
}

// sessionTable is the in-memory session store. A SQLite/Redis backend is the
// SEAM-STORE drop-in; sessions are cheap and process-local for v1.
type sessionTable struct {
	mu   sync.Mutex
	now  func() time.Time
	byID map[string]session
}

func newSessionTable() *sessionTable {
	return &sessionTable{now: time.Now, byID: map[string]session{}}
}

// create mints a session id + CSRF token for sub/email and stores it.
func (t *sessionTable) create(sub, email string, breakGlass bool) (id string, sess session, err error) {
	sid, err := randToken()
	if err != nil {
		return "", session{}, err
	}
	csrf, err := randToken()
	if err != nil {
		return "", session{}, err
	}
	sess = session{Sub: sub, Email: email, CSRF: csrf, BreakGlass: breakGlass, Expires: t.now().Add(sessionTTL)}
	t.mu.Lock()
	t.byID[sid] = sess
	t.mu.Unlock()
	return sid, sess, nil
}

// get returns the session for id if present and unexpired.
func (t *sessionTable) get(id string) (session, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	s, ok := t.byID[id]
	if !ok {
		return session{}, false
	}
	if t.now().After(s.Expires) {
		delete(t.byID, id)
		return session{}, false
	}
	return s, true
}

// destroy removes a session (logout).
func (t *sessionTable) destroy(id string) {
	t.mu.Lock()
	delete(t.byID, id)
	t.mu.Unlock()
}

// fromRequest resolves the session bound to r's session cookie, if any.
func (t *sessionTable) fromRequest(r *http.Request) (session, bool) {
	c, err := r.Cookie(sessionCookie)
	if err != nil || c.Value == "" {
		return session{}, false
	}
	return t.get(c.Value)
}

// setSessionCookie writes the session cookie (HttpOnly, Secure, SameSite=Lax).
func setSessionCookie(w http.ResponseWriter, id string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    id,
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   int(sessionTTL.Seconds()),
	})
}

// clearSessionCookie expires the session cookie (logout).
func clearSessionCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookie,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   -1,
	})
}

// csrfMatches reports whether r carries the session's CSRF token (constant-time).
func csrfMatches(r *http.Request, s session) bool {
	presented := r.Header.Get(csrfHeader)
	if presented == "" {
		presented = r.FormValue("csrf_token")
	}
	if presented == "" || s.CSRF == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(presented), []byte(s.CSRF)) == 1
}

// randToken returns 256 bits of hex randomness (session id / CSRF token).
func randToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
