package server

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"tokenomics/internal/ca"
	"tokenomics/internal/enroll"
	"tokenomics/internal/store"
)

// enrollFixture wires a real Server (with a device CA) behind an httptest TLS
// server that REQUESTS client certs, so the mTLS renew path can be exercised.
type enrollFixture struct {
	ts    *httptest.Server
	store *store.Memory
	ca    *ca.CA
	now   time.Time
}

func newEnrollFixture(t *testing.T) *enrollFixture {
	t.Helper()
	m, err := store.New()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	m.SetNow(func() time.Time { return now })
	c, err := ca.New()
	if err != nil {
		t.Fatal(err)
	}
	srv := New(Config{
		Store: m, Auth: HeaderAuth, CA: c,
		ServerSPKI: "test-spki", Now: func() time.Time { return now },
	})
	ts := httptest.NewUnstartedServer(srv.Handler())
	ts.TLS = &tls.Config{ClientAuth: tls.RequestClientCert, MinVersion: tls.VersionTLS12}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return &enrollFixture{ts: ts, store: m, ca: c, now: now}
}

// mintToken mints an enrollment token via the admin route and returns its
// plaintext + id.
func (f *enrollFixture) mintToken(t *testing.T, role Role) (token, id string, status int) {
	t.Helper()
	req, _ := http.NewRequest("POST", f.ts.URL+"/v1/enroll/token", bytes.NewReader([]byte(`{"name":"laptop"}`)))
	req.Header.Set("X-Dev-Role", string(role))
	req.Header.Set("X-Dev-Sub", "owner-1")
	resp := f.do(t, noCertClient(f), req)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		return "", "", resp.StatusCode
	}
	var mr struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	decode(t, resp, &mr)
	return mr.Token, mr.ID, resp.StatusCode
}

// enroll posts an enrollment with a fresh device key. It returns the parsed
// response, the device key PEM (for the client cert on renew), and the status.
func (f *enrollFixture) enroll(t *testing.T, token, clientAssertedDevID string) (enroll.Response, []byte, int) {
	t.Helper()
	keyPEM, csrPEM, err := enroll.GenerateCSR("ignored-cn")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(enroll.Request{Token: token, Name: "my-laptop", CSR: string(csrPEM), DevID: clientAssertedDevID})
	req, _ := http.NewRequest("POST", f.ts.URL+"/v1/enroll", bytes.NewReader(body))
	resp := f.do(t, noCertClient(f), req)
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return enroll.Response{}, nil, resp.StatusCode
	}
	var er enroll.Response
	decode(t, resp, &er)
	return er, keyPEM, resp.StatusCode
}

func (f *enrollFixture) do(t *testing.T, client *http.Client, req *http.Request) *http.Response {
	t.Helper()
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL.Path, err)
	}
	return resp
}

func noCertClient(f *enrollFixture) *http.Client {
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
}

// mtlsClient presents certPEM/keyPEM as a client cert (the renew authenticator).
func mtlsClient(t *testing.T, certPEM, keyPEM []byte) *http.Client {
	t.Helper()
	pair, err := tls.X509KeyPair(certPEM, keyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
		InsecureSkipVerify: true, Certificates: []tls.Certificate{pair},
	}}}
}

func decode(t *testing.T, resp *http.Response, v any) {
	t.Helper()
	b, _ := io.ReadAll(resp.Body)
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("decode %s: %v", string(b), err)
	}
}

// ---- VAL-ENROLL-001: opaque, server-authoritative, stable dev_id -----------

func TestEnroll_OpaqueServerAuthoritativeDevID(t *testing.T) {
	f := newEnrollFixture(t)
	tok1, _, _ := f.mintToken(t, RoleOwner)
	tok2, _, _ := f.mintToken(t, RoleOwner)

	// Client ASSERTS its own dev_id / name; the server must ignore them.
	er1, _, st1 := f.enroll(t, tok1, "dev-attacker-chosen")
	if st1 != 200 {
		t.Fatalf("enroll1 status = %d", st1)
	}
	if er1.DevID == "" || er1.DevID == "dev-attacker-chosen" {
		t.Fatalf("dev_id = %q; must be server-generated, not the client value", er1.DevID)
	}
	if len(er1.DevID) < 12 { // "dev-" + 16 bytes hex
		t.Fatalf("dev_id %q not opaque enough", er1.DevID)
	}

	er2, _, _ := f.enroll(t, tok2, "dev-attacker-chosen")
	if er2.DevID == er1.DevID {
		t.Fatal("two enrollments produced the SAME dev_id; must be distinct opaque ids")
	}

	// DB assertion: dev_id present as the devs PK.
	if _, err := f.store.Dev(context.Background(), er1.DevID); err != nil {
		t.Fatalf("dev_id not present as devs PK: %v", err)
	}
}

// ---- VAL-ENROLL-002: tokens single-use, ≤24h, hashed-only ------------------

func TestEnroll_TokenSingleUseAndHashedOnly(t *testing.T) {
	f := newEnrollFixture(t)
	tok, id, _ := f.mintToken(t, RoleOwner)

	if _, _, st := f.enroll(t, tok, ""); st != 200 {
		t.Fatalf("first enroll status = %d, want 200", st)
	}
	// Replay the same token → rejected (burned).
	if _, _, st := f.enroll(t, tok, ""); st == 200 {
		t.Fatal("token replay succeeded; single-use not enforced")
	}

	// DB inspection: only a hash is stored, no plaintext anywhere, used_at set.
	toks, _ := f.store.EnrollTokens(context.Background())
	var found *store.EnrollToken
	for i := range toks {
		if toks[i].ID == id {
			found = &toks[i]
		}
	}
	if found == nil {
		t.Fatal("token row missing")
	}
	if found.TokenHash == "" || found.TokenHash == tok {
		t.Fatalf("token_hash %q must be a hash, never the plaintext %q", found.TokenHash, tok)
	}
	if !found.Used() {
		t.Fatal("used_at not set after successful enroll")
	}
	// The struct type carries no plaintext field at all — marshal + scan.
	raw, _ := json.Marshal(found)
	if bytes.Contains(raw, []byte(tok)) {
		t.Fatalf("plaintext token leaked in token row: %s", raw)
	}
}

func TestEnroll_ExpiredTokenRejected(t *testing.T) {
	f := newEnrollFixture(t)
	// Directly seed an already-expired token (hash of "expired").
	past := f.now.Add(-time.Hour)
	_, _ = f.store.CreateEnrollToken(context.Background(), "old", hashToken("expired-secret"), past, "owner-1")
	if _, _, st := f.enroll(t, "expired-secret", ""); st == 200 {
		t.Fatal("expired token enrolled; want rejection")
	}
}

func TestMintToken_TTLClampedTo24h(t *testing.T) {
	f := newEnrollFixture(t)
	req, _ := http.NewRequest("POST", f.ts.URL+"/v1/enroll/token", bytes.NewReader([]byte(`{"name":"x","ttl":"200h"}`)))
	req.Header.Set("X-Dev-Role", string(RoleOwner))
	req.Header.Set("X-Dev-Sub", "owner-1")
	resp := f.do(t, noCertClient(f), req)
	defer resp.Body.Close()
	var mr struct {
		ExpiresAt time.Time `json:"expires_at"`
	}
	decode(t, resp, &mr)
	if mr.ExpiresAt.After(f.now.Add(maxEnrollTokenTTL + time.Second)) {
		t.Fatalf("expiry %v exceeds 24h ceiling", mr.ExpiresAt)
	}
}

// ---- VAL-ENROLL-004: renew on current cert, no admin token; denylist -------

func TestRenew_SameDevID_NoTokenAndDenylist(t *testing.T) {
	f := newEnrollFixture(t)
	tok, _, _ := f.mintToken(t, RoleOwner)
	er, keyPEM, _ := f.enroll(t, tok, "")
	certPEM := []byte(er.Cert)

	// Renew authenticated ONLY by the current mTLS cert (no token).
	client := mtlsClient(t, certPEM, keyPEM)
	_, csr2, _ := enroll.GenerateCSR("cn")
	body, _ := json.Marshal(enroll.RenewRequest{CSR: string(csr2)})
	req, _ := http.NewRequest("POST", f.ts.URL+"/v1/renew", bytes.NewReader(body))
	resp := f.do(t, client, req)
	var rr enroll.RenewResponse
	decode(t, resp, &rr)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("renew status = %d, want 200", resp.StatusCode)
	}
	if rr.DevID != er.DevID {
		t.Fatalf("renew changed dev_id: %q → %q", er.DevID, rr.DevID)
	}
	if rr.Cert == er.Cert {
		t.Fatal("renew returned the identical cert; want a fresh one")
	}

	// Renew WITHOUT a client cert → 401.
	req2, _ := http.NewRequest("POST", f.ts.URL+"/v1/renew", bytes.NewReader(body))
	resp2 := f.do(t, noCertClient(f), req2)
	resp2.Body.Close()
	if resp2.StatusCode != 401 {
		t.Fatalf("renew without cert = %d, want 401", resp2.StatusCode)
	}

	// Denylist the original serial → that cert can no longer self-renew.
	serial := ca.SerialHex(parseCertPEM(t, certPEM))
	if err := f.store.DenylistCert(context.Background(), serial); err != nil {
		t.Fatal(err)
	}
	req3, _ := http.NewRequest("POST", f.ts.URL+"/v1/renew", bytes.NewReader(body))
	resp3 := f.do(t, client, req3)
	resp3.Body.Close()
	if resp3.StatusCode != 403 {
		t.Fatalf("denylisted renew = %d, want 403", resp3.StatusCode)
	}
}

// ---- VAL-ENROLL-005: version_floor reflects server DesiredState Version -----

func TestEnrollAndRenew_VersionFloor(t *testing.T) {
	f := newEnrollFixture(t)
	tok, _, _ := f.mintToken(t, RoleOwner)
	er, keyPEM, _ := f.enroll(t, tok, "")
	if er.VersionFloor != 0 {
		t.Fatalf("initial version_floor = %d, want 0", er.VersionFloor)
	}

	// Advance the server's authoritative DesiredState Version for this device.
	if err := f.store.SetDesiredVersion(context.Background(), er.DevID, 42); err != nil {
		t.Fatal(err)
	}
	client := mtlsClient(t, []byte(er.Cert), keyPEM)
	_, csr2, _ := enroll.GenerateCSR("cn")
	body, _ := json.Marshal(enroll.RenewRequest{CSR: string(csr2)})
	req, _ := http.NewRequest("POST", f.ts.URL+"/v1/renew", bytes.NewReader(body))
	resp := f.do(t, client, req)
	var rr enroll.RenewResponse
	decode(t, resp, &rr)
	resp.Body.Close()
	if rr.VersionFloor != 42 {
		t.Fatalf("renew version_floor = %d, want 42 (advanced server Version)", rr.VersionFloor)
	}
}

// ---- VAL-ENROLL-006: admin mint/list/revoke, gated, no plaintext in list ----

func TestEnrollTokenAdmin_MintListRevoke(t *testing.T) {
	f := newEnrollFixture(t)

	// Unauthenticated mint → 401; incapable role (Viewer) → 403.
	if _, _, st := f.mintToken(t, RoleViewer); st != 403 {
		t.Fatalf("viewer mint = %d, want 403", st)
	}

	tok, id, st := f.mintToken(t, RoleOwner)
	if st != 201 {
		t.Fatalf("owner mint = %d, want 201", st)
	}

	// List: no plaintext, only id/name/expiry/used-state.
	lreq, _ := http.NewRequest("GET", f.ts.URL+"/v1/enroll/tokens", nil)
	lreq.Header.Set("X-Dev-Role", string(RoleOwner))
	lreq.Header.Set("X-Dev-Sub", "owner-1")
	lresp := f.do(t, noCertClient(f), lreq)
	lbody, _ := io.ReadAll(lresp.Body)
	lresp.Body.Close()
	if bytes.Contains(lbody, []byte(tok)) {
		t.Fatalf("token list leaked plaintext: %s", lbody)
	}
	if !bytes.Contains(lbody, []byte(id)) {
		t.Fatalf("token list missing id %s: %s", id, lbody)
	}

	// Revoke by id, then an enroll with the revoked token fails.
	dreq, _ := http.NewRequest("DELETE", f.ts.URL+"/v1/enroll/token/"+id, nil)
	dreq.Header.Set("X-Dev-Role", string(RoleOwner))
	dreq.Header.Set("X-Dev-Sub", "owner-1")
	dresp := f.do(t, noCertClient(f), dreq)
	dresp.Body.Close()
	if dresp.StatusCode != http.StatusNoContent {
		t.Fatalf("revoke = %d, want 204", dresp.StatusCode)
	}
	if _, _, est := f.enroll(t, tok, ""); est == 200 {
		t.Fatal("revoked token still enrolled")
	}
}

func TestEnroll_NoCA_ServiceUnavailable(t *testing.T) {
	m, _ := store.New()
	srv := New(Config{Store: m, Auth: HeaderAuth}) // no CA
	ts := httptest.NewTLSServer(srv.Handler())
	defer ts.Close()
	client := &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}
	resp, err := client.Post(ts.URL+"/v1/enroll", "application/json", bytes.NewReader([]byte(`{"token":"x","csr":"y"}`)))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("enroll without CA = %d, want 503", resp.StatusCode)
	}
}

func parseCertPEM(t *testing.T, certPEM []byte) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("not PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}
