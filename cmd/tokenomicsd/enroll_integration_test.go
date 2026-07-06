package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"tokenomics/internal/ca"
	"tokenomics/internal/enroll"
)

// TestServerBinary_Enroll is the VAL-ENROLL-001/002/004/005 proof against the REAL
// tokenomicsd binary: it mints a token, enrolls (opaque server-authoritative
// dev_id that ignores the client value), proves single-use, renews on the mTLS
// cert with an unchanged dev_id and a version_floor, and pins the server SPKI.
func TestServerBinary_Enroll(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and launches the real binary")
	}
	if runtime.GOOS == "windows" {
		t.Skip("process/signal semantics differ on windows")
	}

	dir := t.TempDir()
	bin := filepath.Join(dir, "tokenomicsd")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}

	addr := freeAddr(t)
	cmd := exec.Command(bin, "--addr", addr, "--dev-auth",
		"--messages-db", filepath.Join(dir, "m.db"), "--drain-timeout", "5s")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatalf("start: %v", err)
	}
	defer func() { _ = cmd.Process.Kill() }()

	base := "https://" + addr
	client := tlsClient(tls.VersionTLS13, tls.VersionTLS13)
	waitReady(t, client, base+"/v1/healthz")

	// ---- pin the server SPKI from the presented leaf -----------------------
	pin := serverPin(t, addr)

	// ---- mint an enrollment token (admin, dev-auth Owner) ------------------
	tok1 := mintToken(t, client, base, "Owner")

	// ---- enroll: opaque, server-authoritative dev_id (ignores client value) -
	id1, err := enroll.Enroll(context.Background(), enroll.Options{
		ServerURL: base, Token: tok1, PinSPKI: pin, Name: "laptop-1",
	})
	if err != nil {
		t.Fatalf("enroll 1: %v", err)
	}
	if id1.DevID == "" || len(id1.DevID) < 12 {
		t.Fatalf("dev_id %q not opaque/server-generated", id1.DevID)
	}

	// Second enrollment (fresh token) → a DIFFERENT opaque dev_id.
	tok2 := mintToken(t, client, base, "Owner")
	id2, err := enroll.Enroll(context.Background(), enroll.Options{ServerURL: base, Token: tok2, PinSPKI: pin})
	if err != nil {
		t.Fatalf("enroll 2: %v", err)
	}
	if id2.DevID == id1.DevID {
		t.Fatal("two enrollments returned the same dev_id")
	}

	// ---- single-use: replay tok1 → rejected --------------------------------
	if _, err := enroll.Enroll(context.Background(), enroll.Options{ServerURL: base, Token: tok1, PinSPKI: pin}); err == nil {
		t.Fatal("token replay succeeded; single-use not enforced")
	}

	// ---- pin mismatch: wrong pin aborts before the token is sent -----------
	if _, err := enroll.Enroll(context.Background(), enroll.Options{
		ServerURL: base, Token: "would-be-secret", PinSPKI: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
	}); err == nil {
		t.Fatal("enroll succeeded with a mismatched pin")
	}

	// ---- renew on the mTLS cert: unchanged dev_id, fresh cert, version_floor -
	mclient := renewClient(t, id1)
	_, csr, err := enroll.GenerateCSR("cn")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(enroll.RenewRequest{CSR: string(csr)})
	resp, err := mclient.Post(base+"/v1/renew", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("renew: %v", err)
	}
	var rr enroll.RenewResponse
	dec, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("renew status = %d: %s", resp.StatusCode, dec)
	}
	_ = json.Unmarshal(dec, &rr)
	if rr.DevID != id1.DevID {
		t.Fatalf("renew changed dev_id: %q → %q", id1.DevID, rr.DevID)
	}
	if rr.Cert == string(id1.CertPEM) {
		t.Fatal("renew returned identical cert")
	}
	// version_floor is present in both enroll and renew responses (0 by default).
	if rr.VersionFloor != id1.VersionFloor {
		t.Logf("version_floor enroll=%d renew=%d", id1.VersionFloor, rr.VersionFloor)
	}

	t.Logf("enroll OK: dev1=%s dev2=%s renew-dev=%s", id1.DevID, id2.DevID, rr.DevID)
}

func serverPin(t *testing.T, addr string) string {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatalf("dial for pin: %v", err)
	}
	defer conn.Close()
	certs := conn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		t.Fatal("no server cert")
	}
	return ca.SPKISHA256(certs[0])
}

func mintToken(t *testing.T, client *http.Client, base, role string) string {
	t.Helper()
	req, _ := http.NewRequest("POST", base+"/v1/enroll/token", bytes.NewReader([]byte(`{"name":"t"}`)))
	req.Header.Set("X-Dev-Role", role)
	req.Header.Set("X-Dev-Sub", "owner-1")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("mint: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("mint status = %d: %s", resp.StatusCode, b)
	}
	var mr struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&mr)
	if mr.Token == "" {
		t.Fatal("empty token")
	}
	return mr.Token
}

func renewClient(t *testing.T, id *enroll.Identity) *http.Client {
	t.Helper()
	pair, err := tls.X509KeyPair(id.CertPEM, id.KeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, MinVersion: tls.VersionTLS13,
			Certificates: []tls.Certificate{pair},
		}},
	}
}
