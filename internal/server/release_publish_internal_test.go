package server

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tokenomics/internal/sign"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// releaseEnv is a server wired with a real online sub-key SIGNER and the fixture
// ROOT verify key (Config.RootPub), driven over the dev-auth header seam so admin
// + agent routes need no PKI. It is the harness for the release-pointer publish
// route: the admin publishes a ROOT-signed pointer, the agent pulls the resulting
// signed DesiredState.
type releaseEnv struct {
	ts *httptest.Server
	fx *store.Fixture
}

const relSHA = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

func newReleaseEnv(t *testing.T) *releaseEnv {
	t.Helper()
	fx, err := store.Seed()
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	subKeyID, subKeyPriv := fx.SubKeySigner()
	signer, err := sign.NewSubKeySigner(subKeyID, subKeyPriv)
	if err != nil {
		t.Fatalf("signer: %v", err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := New(Config{
		Store:   fx.Store,
		Auth:    HeaderAuth,
		AgentID: HeaderAgentID,
		Signer:  signer,
		RootPub: []ed25519.PublicKey{fx.RootPub},
		Logger:  quiet,
	})
	ts := httptest.NewUnstartedServer(srv)
	ts.EnableHTTP2 = true
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return &releaseEnv{ts: ts, fx: fx}
}

// adminPOST issues POST path as an Admin (X-Dev-Role/Sub) with a JSON body.
func (e *releaseEnv) adminPOST(t *testing.T, path, sub string, body any) *http.Response {
	t.Helper()
	b, _ := json.Marshal(body)
	r, _ := http.NewRequest("POST", e.ts.URL+path, bytes.NewReader(b))
	r.Header.Set("X-Dev-Role", "Admin")
	r.Header.Set("X-Dev-Sub", sub)
	resp, err := e.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

// desiredRelease pulls devID's DesiredState over /v1/desired and returns its
// Release pointer (nil if unset).
func (e *releaseEnv) desiredRelease(t *testing.T, devID string) *wire.ReleasePtr {
	t.Helper()
	r, _ := http.NewRequest("GET", e.ts.URL+"/v1/desired", nil)
	r.Header.Set("X-Dev-ID", devID)
	resp, err := e.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("GET /v1/desired: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/desired = %d", resp.StatusCode)
	}
	var out struct {
		Desired wire.DesiredState `json:"desired"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode desired: %v", err)
	}
	return out.Desired.Release
}

// auditActionCount returns how many audit rows carry the given action.
func (e *releaseEnv) auditActionCount(t *testing.T, action string) int {
	t.Helper()
	r, _ := http.NewRequest("GET", e.ts.URL+"/v1/audit", nil)
	r.Header.Set("X-Dev-Role", "Admin")
	r.Header.Set("X-Dev-Sub", "admin-1")
	resp, err := e.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("GET /v1/audit: %v", err)
	}
	defer resp.Body.Close()
	var out struct {
		Audit []struct {
			Action string `json:"action"`
		} `json:"audit"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode audit: %v", err)
	}
	n := 0
	for _, a := range out.Audit {
		if a.Action == action {
			n++
		}
	}
	return n
}

// TestPublishRelease_ScopedSigned_StoredAndAgentVisible: a valid ROOT-signed
// pointer targeted at a device is stored into that device's DesiredState.Release,
// visible on the agent's /v1/desired pull, and audited exactly once (release.publish).
func TestPublishRelease_ScopedSigned_StoredAndAgentVisible(t *testing.T) {
	e := newReleaseEnv(t)
	sig := e.fx.SignRelease("v9.9.9", relSHA, "stable")

	resp := e.adminPOST(t, "/v1/releases", "admin-1", map[string]any{
		"version": "v9.9.9", "sha256": relSHA, "ring": "stable", "sig": sig, "target": "dev:dev-alice",
	})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("publish = %d, want 200", resp.StatusCode)
	}
	var pub struct {
		Published bool `json:"published"`
		Reissued  int  `json:"reissued"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&pub)
	if !pub.Published || pub.Reissued < 1 {
		t.Fatalf("publish body = %+v, want published + reissued>=1", pub)
	}

	rel := e.desiredRelease(t, "dev-alice")
	if rel == nil {
		t.Fatal("DesiredState.Release nil after publish (agent would never self-update)")
	}
	if rel.Version != "v9.9.9" || rel.SHA256 != relSHA || len(rel.Sig) == 0 {
		t.Fatalf("agent-visible pointer = %+v, want v9.9.9 + sha + ROOT sig", rel)
	}
	// The pointer that reached the agent must itself pass ROOT verification.
	if err := sign.VerifyRelease(*rel, "", e.rootTS(), time.Now()); err != nil {
		t.Fatalf("agent-visible pointer fails ROOT verify: %v", err)
	}
	if n := e.auditActionCount(t, "release.publish"); n != 1 {
		t.Fatalf("release.publish audit rows = %d, want exactly 1", n)
	}
}

// TestPublishRelease_BadSig_400_NotStored: a pointer whose signature does not
// verify (version mismatch) is rejected 400 and NEVER written to desired state.
func TestPublishRelease_BadSig_400_NotStored(t *testing.T) {
	e := newReleaseEnv(t)
	sig := e.fx.SignRelease("v1.0.0", relSHA, "stable") // signs v1.0.0…

	resp := e.adminPOST(t, "/v1/releases", "admin-1", map[string]any{
		"version": "v2.0.0", "sha256": relSHA, "ring": "stable", "sig": sig, "target": "dev:dev-alice", // …but claims v2.0.0
	})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad-sig publish = %d, want 400", resp.StatusCode)
	}
	if rel := e.desiredRelease(t, "dev-alice"); rel != nil {
		t.Fatalf("bad-sig pointer was stored (%+v), want nothing written", rel)
	}
}

// TestPublishRelease_FleetWide_PendingApprovalFirst: a fleet-wide ("*") publish is
// queued behind four-eyes — nothing is applied until a DISTINCT approver co-signs.
func TestPublishRelease_FleetWide_PendingApprovalFirst(t *testing.T) {
	e := newReleaseEnv(t)
	sig := e.fx.SignRelease("v5.0.0", relSHA, "beta")

	resp := e.adminPOST(t, "/v1/releases", "admin-1", map[string]any{
		"version": "v5.0.0", "sha256": relSHA, "ring": "beta", "sig": sig, "target": "*",
	})
	if resp.StatusCode != http.StatusAccepted {
		resp.Body.Close()
		t.Fatalf("fleet publish = %d, want 202 pending", resp.StatusCode)
	}
	var pend struct {
		Pending    bool   `json:"pending"`
		ApprovalID string `json:"approval_id"`
		Op         string `json:"op"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&pend)
	resp.Body.Close()
	if !pend.Pending || pend.ApprovalID == "" || pend.Op != store.OpRelease {
		t.Fatalf("fleet publish body = %+v, want pending release approval", pend)
	}
	// Not applied yet.
	if rel := e.desiredRelease(t, "dev-alice"); rel != nil {
		t.Fatalf("fleet pointer applied before co-sign (%+v)", rel)
	}

	// Distinct second approver co-signs → applied.
	appr := e.adminPOST(t, "/v1/approvals/"+pend.ApprovalID+"/approve", "admin-2", nil)
	if appr.StatusCode != http.StatusOK {
		appr.Body.Close()
		t.Fatalf("co-sign = %d, want 200", appr.StatusCode)
	}
	appr.Body.Close()

	rel := e.desiredRelease(t, "dev-alice")
	if rel == nil || rel.Version != "v5.0.0" {
		t.Fatalf("fleet pointer not applied on co-sign: %+v", rel)
	}
}

// TestPublishRelease_NoCSRF_403: over the OIDC session path the publish mutation is
// CSRF-gated exactly like its siblings — a cookie-session request without the CSRF
// token is refused 403 before the handler runs.
func TestPublishRelease_NoCSRF_403(t *testing.T) {
	e := newRBACEnv(t)
	cookie, _ := e.loginAs(t, "owner-1", "owner@corp.test")
	rr := e.do("POST", "/v1/releases", cookie, "", `{"version":"v1.0.0","sha256":"`+relSHA+`","ring":"stable"}`)
	if rr.Code != http.StatusForbidden {
		t.Fatalf("CSRF-less publish = %d, want 403", rr.Code)
	}
}

// rootTS exposes the env server's ROOT trust store for the agent-parity verify.
func (e *releaseEnv) rootTS() sign.TrustStore {
	return sign.TrustStore{Keys: []wire.KeyRef{{Pub: []byte(e.fx.RootPub), Role: sign.RoleRoot}}}
}
