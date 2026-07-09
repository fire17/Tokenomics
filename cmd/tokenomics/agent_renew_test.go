package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/ca"
	"tokenomics/internal/enroll"
	"tokenomics/internal/server"
	"tokenomics/internal/store"
)

// rtFunc adapts a function to an http.RoundTripper so the renew exchange can be
// exercised without binding a socket (the sandbox forbids bind).
type rtFunc func(*http.Request) (*http.Response, error)

func (f rtFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func renewTmpFiles(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	outF, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	errF, err := os.CreateTemp(t.TempDir(), "err")
	if err != nil {
		t.Fatal(err)
	}
	return outF, errF
}

// doRenew forwards the CSR to /v1/renew and decodes the reissued cert.
func TestDoRenew_DecodesRenewedCert(t *testing.T) {
	want := enroll.RenewResponse{Cert: "CERTPEM", CA: "CAPEM", DevID: "dev-abc", VersionFloor: 42}
	var gotPath, gotCSR string
	client := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		gotPath = r.URL.Path
		var req enroll.RenewRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		gotCSR = req.CSR
		b, _ := json.Marshal(want)
		return &http.Response{
			StatusCode: http.StatusOK,
			Body:       io.NopCloser(strings.NewReader(string(b))),
			Header:     make(http.Header),
		}, nil
	})}
	got, err := doRenew(client, "https://host:8443", "dev-abc", "CSRPEM")
	if err != nil {
		t.Fatalf("doRenew err: %v", err)
	}
	if gotPath != "/v1/renew" {
		t.Errorf("path = %q, want /v1/renew", gotPath)
	}
	if gotCSR != "CSRPEM" {
		t.Errorf("csr forwarded = %q, want CSRPEM", gotCSR)
	}
	if got.Cert != want.Cert || got.DevID != want.DevID || got.VersionFloor != want.VersionFloor {
		t.Errorf("renew response = %+v, want %+v", got, want)
	}
}

// A non-200 (e.g. a denylisted serial 403) is a hard error, never a silent cert.
func TestDoRenew_Non200IsError(t *testing.T) {
	client := &http.Client{Transport: rtFunc(func(r *http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: http.StatusForbidden,
			Body:       io.NopCloser(strings.NewReader("certificate is revoked")),
			Header:     make(http.Header),
		}, nil
	})}
	if _, err := doRenew(client, "https://host:8443", "", "CSRPEM"); err == nil {
		t.Fatal("doRenew on 403 = nil error, want error")
	}
}

// The verb is wired: a missing --server is a usage error (exit 2) before any I/O.
func TestRunAgentRenew_MissingServerIsUsageExit2(t *testing.T) {
	outF, errF := renewTmpFiles(t)
	if code := runAgentRenew([]string{}, outF, errF); code != 2 {
		t.Fatalf("renew without --server exit=%d, want 2", code)
	}
}

// renewCapture reads back everything written to a captured stdout/stderr file.
func renewCapture(t *testing.T, f *os.File) string {
	t.Helper()
	b, err := os.ReadFile(f.Name())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// renewEnrolledFixture stands up a real enroll+renew-capable control plane
// (server.New over store.Memory + ca.New behind TLS that requests client
// certs) and enrolls a device into stateDir via the REAL `agent enroll` verb,
// returning the server URL, the memory store, and the enrolled state dir.
// Unlike enrollTestServer it reports the server's REAL SPKI in the enroll
// response (handler indirection: the pin exists only after StartTLS), because
// the enrolled identity pins that reported SPKI for every later mTLS dial —
// renew included. TOKENOMICS_NO_KEYCHAIN forces the deterministic 0600-file
// key path so the fixture is host-independent.
func renewEnrolledFixture(t *testing.T) (serverURL string, m interface {
	DenylistCert(ctx context.Context, serial string) error
}, stateDir string,
) {
	t.Helper()
	t.Setenv("TOKENOMICS_NO_KEYCHAIN", "1")
	mem, err := store.New()
	if err != nil {
		t.Fatal(err)
	}
	deviceCA, err := ca.New()
	if err != nil {
		t.Fatal(err)
	}
	var h http.Handler
	ts := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r)
	}))
	ts.TLS = &tls.Config{ClientAuth: tls.RequestClientCert, MinVersion: tls.VersionTLS12}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	pin := ca.SPKISHA256(ts.Certificate())
	h = server.New(server.Config{Store: mem, Auth: server.HeaderAuth, CA: deviceCA, ServerSPKI: pin}).Handler()
	seedToken(t, mem, "renew-cli-token")
	stateDir = filepath.Join(t.TempDir(), "agent")
	outF, errF := renewTmpFiles(t)
	code := runAgentEnroll([]string{
		"--token", "renew-cli-token", "--server", ts.URL, "--pin", pin,
		"--name", "renew-box", "--dir", stateDir,
	}, outF, errF)
	if code != 0 {
		t.Fatalf("enroll fixture exit=%d stderr=%s", code, renewCapture(t, errF))
	}
	return ts.URL, mem, stateDir
}

// TestAgentRenewCLI_HeadlessDispatchRotatesCert is the VAL-AGENT-RENEW-001
// evidence: `agent renew` dispatches headlessly (dispatchAgent case "renew",
// agent.go — dossier revamp-A2-agent-loop.md B5 cites agent.go:32; the
// dispatch is the `case "renew"` arm of dispatchAgent, reached from main.go
// before any TUI), calls POST /v1/renew on the REAL server handler
// (handleRenew, internal/server/enroll.go:100; route registered in
// internal/server/routes.go — dossier cites routes.go:164, today the
// `POST /v1/renew` HandleFunc), and persists the reissued cert to the agent
// cert path (<state>/dev.crt) on the SAME dev_id, exit 0.
func TestAgentRenewCLI_HeadlessDispatchRotatesCert(t *testing.T) {
	serverURL, _, stateDir := renewEnrolledFixture(t)

	certPath := filepath.Join(stateDir, "dev.crt")
	before, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("enrolled cert missing: %v", err)
	}
	idBefore, err := enroll.Load(stateDir)
	if err != nil {
		t.Fatal(err)
	}

	outF, errF := renewTmpFiles(t)
	code, handled := dispatchAgent([]string{"agent", "renew", "--server", serverURL, "--state", stateDir}, outF, errF)
	if !handled {
		t.Fatal("`agent renew` was not handled headlessly by dispatchAgent")
	}
	if code != 0 {
		t.Fatalf("agent renew exit=%d, want 0\nstdout=%s\nstderr=%s",
			code, renewCapture(t, outF), renewCapture(t, errF))
	}

	// The renewed cert is WRITTEN to the agent cert path: same file, new bytes,
	// still a parseable cert, still 0600, and the dev_id is unchanged (RES-15).
	after, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatalf("renewed cert missing at agent cert path: %v", err)
	}
	if string(before) == string(after) {
		t.Fatal("dev.crt unchanged after renew; want a rotated cert")
	}
	block, _ := pem.Decode(after)
	if block == nil {
		t.Fatal("renewed dev.crt is not PEM")
	}
	if _, err := x509.ParseCertificate(block.Bytes); err != nil {
		t.Fatalf("renewed dev.crt does not parse: %v", err)
	}
	if fi, err := os.Stat(certPath); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("dev.crt stat=%v mode=%v, want 0600", err, fi.Mode().Perm())
	}
	idAfter, err := enroll.Load(stateDir)
	if err != nil {
		t.Fatalf("identity does not load after renew: %v", err)
	}
	if idAfter.DevID != idBefore.DevID {
		t.Fatalf("renew changed dev_id %q → %q; must stay stable", idBefore.DevID, idAfter.DevID)
	}
	stdout := renewCapture(t, outF)
	if !strings.Contains(stdout, `"renewed":true`) {
		t.Fatalf("stdout missing renewed:true status: %s", stdout)
	}
}

// TestAgentRenewCLI_DenylistedErrorPathIsSecretFree drives the renew error path
// (denylisted serial → server 403, exit 1) and greps the full stdout+stderr
// capture clean of secret-shaped strings (VAL-SAFETY-001) and of the device
// private-key material. A failed renew must also leave the current identity
// intact on disk.
func TestAgentRenewCLI_DenylistedErrorPathIsSecretFree(t *testing.T) {
	serverURL, m, stateDir := renewEnrolledFixture(t)

	certPath := filepath.Join(stateDir, "dev.crt")
	before, err := os.ReadFile(certPath)
	if err != nil {
		t.Fatal(err)
	}
	block, _ := pem.Decode(before)
	if block == nil {
		t.Fatal("enrolled dev.crt is not PEM")
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.DenylistCert(context.Background(), ca.SerialHex(leaf)); err != nil {
		t.Fatal(err)
	}

	outF, errF := renewTmpFiles(t)
	code, handled := dispatchAgent([]string{"agent", "renew", "--server", serverURL, "--state", stateDir}, outF, errF)
	if !handled {
		t.Fatal("`agent renew` was not handled headlessly by dispatchAgent")
	}
	if code != 1 {
		t.Fatalf("denylisted renew exit=%d, want 1\nstdout=%s\nstderr=%s",
			code, renewCapture(t, outF), renewCapture(t, errF))
	}

	capture := renewCapture(t, outF) + renewCapture(t, errF)
	for _, secret := range []string{"sk-ant-", "sk-proj-", "PRIVATE KEY", "eyJ"} {
		if strings.Contains(capture, secret) {
			t.Fatalf("VAL-SAFETY-001: secret-shaped string %q in renew error output:\n%s", secret, capture)
		}
	}
	keyPEM, err := os.ReadFile(filepath.Join(stateDir, "dev.key"))
	if err == nil && len(keyPEM) > 0 && strings.Contains(capture, string(keyPEM)) {
		t.Fatal("device private key echoed into renew error output")
	}

	// Failed renew must not clobber the current cert.
	after, err := os.ReadFile(certPath)
	if err != nil || string(before) != string(after) {
		t.Fatalf("failed renew altered dev.crt (err=%v)", err)
	}
}
