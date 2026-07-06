package server

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"tokenomics/internal/store"
)

// doIdem issues an admin mutation with cookie + CSRF + an Idempotency-Key header
// (the admin-send contract requires the key). Mirrors rbacEnv.do with the extra
// header the message-send path needs.
func (e *rbacEnv) doIdem(method, path, cookie, csrf, idemKey, body string) *httptest.ResponseRecorder {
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
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	rr := httptest.NewRecorder()
	e.srv.ServeHTTP(rr, req)
	return rr
}

// TestThreadPost_AdminToDevSend proves §D bi-directional chat: an Admin SENDS into
// a dev's admin thread (POST /v1/threads/{id}), the message reaches the dev via the
// authoritative pull (Since) From="admin", and an Idempotency-Key re-send is
// deduped to the same row — the admin→dev direction the reviewer flagged as absent.
func TestThreadPost_AdminToDevSend(t *testing.T) {
	e := newRBACEnv(t)
	ctx := context.Background()
	cookie, csrf := e.loginAs(t, "sub-admin", "admin@corp.test")
	if err := e.admins.SetAdminRole(ctx, "sub-admin", RoleAdmin); err != nil {
		t.Fatal(err)
	}
	thread := store.ThreadAdmin("dev-x") // "admin:dev-x"

	rr := e.doIdem("POST", "/v1/threads/"+thread, cookie, csrf, "idem-1", `{"body":"ship it please"}`)
	if rr.Code != http.StatusCreated {
		t.Fatalf("admin send: status=%d body=%s", rr.Code, rr.Body.String())
	}

	page, _, err := e.msgs.Since(ctx, "dev-x", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	var got int
	for _, m := range page {
		if m.ThreadID == thread && m.From == "admin" && m.Kind == "chat" && string(m.Body) == "ship it please" {
			got++
		}
	}
	if got != 1 {
		t.Fatalf("dev-x received %d matching admin messages, want 1 (page=%d)", got, len(page))
	}

	// Idempotent re-send: same key ⇒ no duplicate row (RES-11a/c).
	if rr2 := e.doIdem("POST", "/v1/threads/"+thread, cookie, csrf, "idem-1", `{"body":"ship it please"}`); rr2.Code != http.StatusCreated {
		t.Fatalf("idempotent re-send: status=%d body=%s", rr2.Code, rr2.Body.String())
	}
	page2, _, _ := e.msgs.Since(ctx, "dev-x", 0, 0)
	if len(page2) != len(page) {
		t.Fatalf("idempotent re-send created a duplicate row: %d → %d", len(page), len(page2))
	}
}

// TestThreadPost_AuditorForbidden: a read-only Auditor MUST NOT send (CapMessageDev
// is excluded from Auditor) — the send capability is a server-side authz decision.
func TestThreadPost_AuditorForbidden(t *testing.T) {
	e := newRBACEnv(t)
	ctx := context.Background()
	cookie, csrf := e.loginAs(t, "sub-aud", "aud@corp.test")
	if err := e.admins.SetAdminRole(ctx, "sub-aud", RoleAuditor); err != nil {
		t.Fatal(err)
	}
	rr := e.doIdem("POST", "/v1/threads/"+store.ThreadAdmin("dev-x"), cookie, csrf, "k", `{"body":"nope"}`)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("auditor send: status=%d want 403 body=%s", rr.Code, rr.Body.String())
	}
}

// TestThreadPost_Validation covers the guardrails: peer dev↔dev threads are
// off-limits to admin origination, an empty body / missing Idempotency-Key are 400,
// and a missing CSRF token is 403 before the handler (defense-in-depth).
func TestThreadPost_Validation(t *testing.T) {
	e := newRBACEnv(t)
	ctx := context.Background()
	cookie, csrf := e.loginAs(t, "sub-a", "a@corp.test")
	if err := e.admins.SetAdminRole(ctx, "sub-a", RoleAdmin); err != nil {
		t.Fatal(err)
	}
	admThread := "/v1/threads/" + store.ThreadAdmin("dev-x")

	// Admin may not originate into a peer dev↔dev thread.
	if rr := e.doIdem("POST", "/v1/threads/"+store.ThreadPeer("dev-a", "dev-b"), cookie, csrf, "k1", `{"body":"x"}`); rr.Code != http.StatusForbidden {
		t.Fatalf("peer-thread send: status=%d want 403 body=%s", rr.Code, rr.Body.String())
	}
	// Empty body.
	if rr := e.doIdem("POST", admThread, cookie, csrf, "k2", `{"body":"   "}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("empty body: status=%d want 400 body=%s", rr.Code, rr.Body.String())
	}
	// Missing Idempotency-Key.
	if rr := e.doIdem("POST", admThread, cookie, csrf, "", `{"body":"x"}`); rr.Code != http.StatusBadRequest {
		t.Fatalf("missing idem key: status=%d want 400 body=%s", rr.Code, rr.Body.String())
	}
	// Missing CSRF ⇒ 403 (withCSRF, outermost).
	if rr := e.doIdem("POST", admThread, cookie, "", "k3", `{"body":"x"}`); rr.Code != http.StatusForbidden {
		t.Fatalf("no CSRF: status=%d want 403 body=%s", rr.Code, rr.Body.String())
	}
}
