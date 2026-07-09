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
// + agent routes need no PKI. It is the harness for the two-step release pipeline:
// PUBLISH a ROOT-signed pointer (CapReleasePublish), then DEPLOY it into desired
// state (CapDeploy); the agent pulls the resulting signed DesiredState.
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

// adminPOST issues POST path as an Admin (X-Dev-Role/Sub) with a JSON body (nil ⇒
// no body).
func (e *releaseEnv) adminPOST(t *testing.T, path, sub string, body any) *http.Response {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rdr = bytes.NewReader(b)
	}
	r, _ := http.NewRequest("POST", e.ts.URL+path, rdr)
	r.Header.Set("X-Dev-Role", "Admin")
	r.Header.Set("X-Dev-Sub", sub)
	resp, err := e.ts.Client().Do(r)
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	return resp
}

// publish posts a signed pointer to POST /v1/releases and returns the status.
func (e *releaseEnv) publish(t *testing.T, version, ring string, sig []byte) int {
	t.Helper()
	resp := e.adminPOST(t, "/v1/releases", "admin-1", map[string]any{
		"version": version, "sha256": relSHA, "ring": ring, "sig": sig,
	})
	defer resp.Body.Close()
	return resp.StatusCode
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

// TestRelease_PublishThenDeploy_AgentVisible is the end-to-end pipeline: publish a
// ROOT-signed pointer, deploy it to a device, and the device's /v1/desired unit
// carries the signed pointer (re-signed unit). publish + deploy are each audited
// once via the bus.
func TestRelease_PublishThenDeploy_AgentVisible(t *testing.T) {
	e := newReleaseEnv(t)
	sig := e.fx.SignRelease("v9.9.9", relSHA, "stable")

	if st := e.publish(t, "v9.9.9", "stable", sig); st != http.StatusOK {
		t.Fatalf("publish = %d, want 200", st)
	}
	// Publish alone does NOT touch desired state.
	if rel := e.desiredRelease(t, "dev-alice"); rel != nil {
		t.Fatalf("desired.Release set by publish alone (%+v) — deploy is a separate step", rel)
	}

	dep := e.adminPOST(t, "/v1/releases/v9.9.9/deploy", "admin-1", map[string]any{"target": "dev:dev-alice"})
	defer dep.Body.Close()
	if dep.StatusCode != http.StatusOK {
		t.Fatalf("deploy = %d, want 200", dep.StatusCode)
	}
	var out struct {
		Deployed bool `json:"deployed"`
		Reissued int  `json:"reissued"`
	}
	_ = json.NewDecoder(dep.Body).Decode(&out)
	if !out.Deployed || out.Reissued < 1 {
		t.Fatalf("deploy body = %+v, want deployed + reissued>=1", out)
	}

	rel := e.desiredRelease(t, "dev-alice")
	if rel == nil {
		t.Fatal("DesiredState.Release nil after deploy (agent would never self-update)")
	}
	if rel.Version != "v9.9.9" || rel.SHA256 != relSHA || len(rel.Sig) == 0 {
		t.Fatalf("agent-visible pointer = %+v, want v9.9.9 + sha + ROOT sig", rel)
	}
	if err := sign.VerifyRelease(*rel, "", e.rootTS(), time.Now()); err != nil {
		t.Fatalf("agent-visible pointer fails ROOT verify: %v", err)
	}
	if n := e.auditActionCount(t, "release.publish"); n != 1 {
		t.Fatalf("release.publish audit rows = %d, want exactly 1", n)
	}
	if n := e.auditActionCount(t, "release.deploy"); n != 1 {
		t.Fatalf("release.deploy audit rows = %d, want exactly 1", n)
	}
}

// TestPublishRelease_BadSig_400_NotStored: a pointer whose signature does not
// verify (version mismatch) is rejected 400 and NEVER stored (a later deploy 404s).
func TestPublishRelease_BadSig_400_NotStored(t *testing.T) {
	e := newReleaseEnv(t)
	sig := e.fx.SignRelease("v1.0.0", relSHA, "stable") // signs v1.0.0…

	if st := e.publish(t, "v2.0.0", "stable", sig); st != http.StatusBadRequest { // …but claims v2.0.0
		t.Fatalf("bad-sig publish = %d, want 400", st)
	}
	dep := e.adminPOST(t, "/v1/releases/v2.0.0/deploy", "admin-1", map[string]any{"target": "dev:dev-alice"})
	defer dep.Body.Close()
	if dep.StatusCode != http.StatusNotFound {
		t.Fatalf("deploy of never-stored release = %d, want 404", dep.StatusCode)
	}
}

// TestDeployRelease_Unpublished_404: deploying a version that was never published
// is a 404.
func TestDeployRelease_Unpublished_404(t *testing.T) {
	e := newReleaseEnv(t)
	dep := e.adminPOST(t, "/v1/releases/v0.0.0/deploy", "admin-1", map[string]any{"target": "dev:dev-alice"})
	defer dep.Body.Close()
	if dep.StatusCode != http.StatusNotFound {
		t.Fatalf("deploy unpublished = %d, want 404", dep.StatusCode)
	}
}

// TestDeployRelease_FleetWide_PendingApprovalFirst: a fleet-wide ("*") deploy is
// queued behind four-eyes — nothing is applied until a DISTINCT approver co-signs.
func TestDeployRelease_FleetWide_PendingApprovalFirst(t *testing.T) {
	e := newReleaseEnv(t)
	sig := e.fx.SignRelease("v5.0.0", relSHA, "beta")
	if st := e.publish(t, "v5.0.0", "beta", sig); st != http.StatusOK {
		t.Fatalf("publish = %d, want 200", st)
	}

	dep := e.adminPOST(t, "/v1/releases/v5.0.0/deploy", "admin-1", map[string]any{"target": "*"})
	if dep.StatusCode != http.StatusAccepted {
		dep.Body.Close()
		t.Fatalf("fleet deploy = %d, want 202 pending", dep.StatusCode)
	}
	var pend struct {
		Pending    bool   `json:"pending"`
		ApprovalID string `json:"approval_id"`
		Op         string `json:"op"`
	}
	_ = json.NewDecoder(dep.Body).Decode(&pend)
	dep.Body.Close()
	if !pend.Pending || pend.ApprovalID == "" || pend.Op != store.OpRelease {
		t.Fatalf("fleet deploy body = %+v, want pending release approval", pend)
	}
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
