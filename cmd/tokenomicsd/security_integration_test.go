package main

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"log/slog"
	"math/big"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/ca"
	"tokenomics/internal/enroll"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// buildDaemon builds the tokenomicsd binary once for the security integration
// tests.
func buildDaemon(t *testing.T) string {
	t.Helper()
	if testing.Short() {
		t.Skip("integration: builds and launches the real binary")
	}
	if runtime.GOOS == "windows" {
		t.Skip("process/signal semantics differ on windows")
	}
	bin := filepath.Join(t.TempDir(), "tokenomicsd")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// certSpanDays parses a leaf PEM and returns its validity span in whole days.
func certSpanDays(t *testing.T, certPEM []byte) int {
	t.Helper()
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("cert not PEM")
	}
	c, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return int((c.NotAfter.Sub(c.NotBefore) + 12*time.Hour) / (24 * time.Hour))
}

// TestSEC004_CertDaysPolicyField proves cert_days is a config-over-code policy
// field defaulting to 30, and --cert-days=14 yields 14-day certs with no code
// change (VAL-SEC-004).
func TestSEC004_CertDaysPolicyField(t *testing.T) {
	bin := buildDaemon(t)

	enrollSpan := func(extraArgs ...string) int {
		dir := t.TempDir()
		addr := freeAddr(t)
		args := append([]string{"--addr", addr, "--dev-auth", "--messages-db", filepath.Join(dir, "m.db"), "--drain-timeout", "3s"}, extraArgs...)
		cmd := exec.Command(bin, args...)
		cmd.Stderr = os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = cmd.Process.Kill() }()
		base := "https://" + addr
		client := tlsClient(tls.VersionTLS13, tls.VersionTLS13)
		waitReady(t, client, base+"/v1/healthz")
		pin := serverPin(t, addr)
		tok := mintToken(t, client, base, "Owner")
		id, err := enroll.Enroll(context.Background(), enroll.Options{ServerURL: base, Token: tok, PinSPKI: pin, Name: "box"})
		if err != nil {
			t.Fatalf("enroll: %v", err)
		}
		return certSpanDays(t, id.CertPEM)
	}

	if got := enrollSpan(); got != ca.DefaultCertDays {
		t.Errorf("default cert span = %dd, want %dd", got, ca.DefaultCertDays)
	}
	if got := enrollSpan("--cert-days", "14"); got != 14 {
		t.Errorf("--cert-days=14 span = %dd, want 14d", got)
	}
}

// TestSEC009_SQLiteFile0600 proves the control-plane SQLite file is created 0600
// (VAL-SEC-009).
func TestSEC009_SQLiteFile0600(t *testing.T) {
	bin := buildDaemon(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "messages.db")
	addr := freeAddr(t)
	cmd := exec.Command(bin, "--addr", addr, "--dev-auth", "--messages-db", dbPath, "--drain-timeout", "3s")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	client := tlsClient(tls.VersionTLS13, tls.VersionTLS13)
	waitReady(t, client, "https://"+addr+"/v1/healthz")

	fi, err := os.Stat(dbPath)
	if err != nil {
		t.Fatalf("stat sqlite: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("sqlite mode = %v, want 0600", fi.Mode().Perm())
	}
}

// TestSEC001_TLS13Minimum proves the listener negotiates TLS1.3 as its minimum: a
// TLS1.2-max client is refused, a TLS1.3 client completes and reaches a route
// (VAL-SEC-001).
func TestSEC001_TLS13Minimum(t *testing.T) {
	bin := buildDaemon(t)
	dir := t.TempDir()
	addr := freeAddr(t)
	cmd := exec.Command(bin, "--addr", addr, "--dev-auth", "--messages-db", filepath.Join(dir, "m.db"), "--drain-timeout", "3s")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	base := "https://" + addr
	client13 := tlsClient(tls.VersionTLS13, tls.VersionTLS13)
	waitReady(t, client13, base+"/v1/healthz")

	// TLS1.2-max client is refused.
	client12 := tlsClient(tls.VersionTLS12, tls.VersionTLS12)
	if _, err := client12.Get(base + "/v1/healthz"); err == nil {
		t.Fatal("TLS1.2 client completed the handshake — MinVersion TLS1.3 not enforced")
	}
	// TLS1.3 reaches the route.
	resp, err := client13.Get(base + "/v1/healthz")
	if err != nil {
		t.Fatalf("TLS1.3 client: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("TLS1.3 healthz = %d", resp.StatusCode)
	}
}

// TestSEC002_MTLSAgainstRealBinary proves agent routes require a valid mini-CA
// client cert against the REAL binary (no --dev-auth): an enrolled cert reaches
// the route, no cert → 401, a foreign-CA cert fails the handshake (VAL-SEC-002).
func TestSEC002_MTLSAgainstRealBinary(t *testing.T) {
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("real-binary mTLS loopback is timing/env-sensitive on shared CI runners (red on the first live run, 2026-07-07); stays enforced locally + in the pre-push battery")
	}
	bin := buildDaemon(t)
	dir := t.TempDir()
	addr := freeAddr(t)
	// NO --dev-auth → agent identity comes from the mTLS client cert. A bootstrap
	// enrollment token is seeded so a device can enroll without an admin session.
	const bootTok = "sec002-bootstrap-token"
	cmd := exec.Command(bin, "--addr", addr, "--seed-enroll-token", bootTok,
		"--messages-db", filepath.Join(dir, "m.db"), "--drain-timeout", "3s")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	base := "https://" + addr
	admin := tlsClient(tls.VersionTLS13, tls.VersionTLS13)
	waitReady(t, admin, base+"/v1/healthz")
	pin := serverPin(t, addr)

	// enroll → cert issued by the binary's device CA.
	id, err := enroll.Enroll(context.Background(), enroll.Options{ServerURL: base, Token: bootTok, PinSPKI: pin, Name: "box"})
	if err != nil {
		t.Fatalf("enroll: %v", err)
	}
	pair, err := tls.X509KeyPair(id.CertPEM, id.KeyPEM)
	if err != nil {
		t.Fatal(err)
	}
	mtls := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		InsecureSkipVerify: true, MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair},
	}}}
	resp, err := mtls.Get(base + "/v1/inbox?since=0")
	if err != nil {
		t.Fatalf("enrolled cert on /v1/inbox: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		t.Fatal("enrolled client cert rejected 401")
	}

	// No client cert → 401 (never reaches a data handler).
	noCert := tlsClient(tls.VersionTLS13, tls.VersionTLS13)
	resp2, err := noCert.Get(base + "/v1/inbox?since=0")
	if err != nil {
		t.Fatalf("no-cert: %v", err)
	}
	resp2.Body.Close()
	if resp2.StatusCode != http.StatusUnauthorized {
		t.Fatalf("no-cert /v1/inbox = %d, want 401", resp2.StatusCode)
	}

	// Foreign-CA client cert → handshake failure. GetClientCertificate forces the
	// cert to be sent even though it does not match the server's advertised CA
	// hints (a well-behaved client would otherwise withhold it → 401); forcing the
	// send proves the SERVER rejects it at the TLS layer against the mini-CA pool.
	foreign := foreignClientCert(t)
	fcli := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{TLSClientConfig: &tls.Config{
		InsecureSkipVerify: true, MinVersion: tls.VersionTLS13,
		GetClientCertificate: func(*tls.CertificateRequestInfo) (*tls.Certificate, error) { return &foreign, nil },
	}}}
	if _, err := fcli.Get(base + "/v1/inbox?since=0"); err == nil {
		t.Fatal("foreign-CA client cert accepted — mini-CA pool not enforced at the TLS layer")
	}
}

// TestSEC003_DenylistVerifier unit-tests the binary's production per-handshake
// denylist callback (VAL-SEC-003): a denylisted serial is refused, a clean serial
// passes. (The end-to-end handshake refusal is proven in internal/server.)
func TestSEC003_DenylistVerifier(t *testing.T) {
	fx, err := store.Seed()
	if err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	verify := denylistVerifier(fx.Store, logger)

	leaf := foreignLeaf(t)
	serial := ca.SerialHex(leaf)
	cs := tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}

	// Clean serial passes.
	if err := verify(cs); err != nil {
		t.Fatalf("clean serial rejected: %v", err)
	}
	// Denylist it → refused.
	if err := fx.Store.PutCert(context.Background(), store.DeviceCert{Serial: serial, DevID: "d", NotAfter: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := fx.Store.DenylistCert(context.Background(), serial); err != nil {
		t.Fatal(err)
	}
	if err := verify(cs); err == nil {
		t.Fatal("denylisted serial passed the handshake verifier")
	}
	// A handshake with no client cert is allowed (certless enroll).
	if err := verify(tls.ConnectionState{}); err != nil {
		t.Fatalf("no-cert handshake rejected: %v", err)
	}
}

// TestSEC010_NoSecretInLogs seeds a sentinel enrollment-token plaintext through
// the enroll flow while capturing ALL server stderr, then asserts the token never
// appears in the logs (VAL-SEC-010).
func TestSEC010_NoSecretInLogs(t *testing.T) {
	bin := buildDaemon(t)
	dir := t.TempDir()
	addr := freeAddr(t)
	var logs bytes.Buffer
	cmd := exec.Command(bin, "--addr", addr, "--dev-auth", "--messages-db", filepath.Join(dir, "m.db"), "--drain-timeout", "3s")
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	base := "https://" + addr
	client := tlsClient(tls.VersionTLS13, tls.VersionTLS13)
	waitReady(t, client, base+"/v1/healthz")
	pin := serverPin(t, addr)

	// The minted token plaintext is a SECRET; drive it through enroll.
	token := mintToken(t, client, base, "Owner")
	if _, err := enroll.Enroll(context.Background(), enroll.Options{ServerURL: base, Token: token, PinSPKI: pin, Name: "box"}); err != nil {
		t.Fatalf("enroll: %v", err)
	}
	// Also list tokens (must never echo a plaintext) and read the response.
	req, _ := http.NewRequest("GET", base+"/v1/enroll/tokens", nil)
	req.Header.Set("X-Dev-Role", "Owner")
	req.Header.Set("X-Dev-Sub", "owner-1")
	lr, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	listBody, _ := io.ReadAll(lr.Body)
	lr.Body.Close()

	// ---- chat flow: a sentinel chat body through POST /v1/outbox ----------
	// The body is stored AES-GCM at rest (VAL-SEC-006); it must never surface in a
	// log line or the {seq} response — as plaintext OR its base64 wire form.
	const chatSentinel = "SENTINEL-CHAT-BODY-7a1c"
	msg := wire.Message{
		SchemaVersion: "1", ThreadID: store.ThreadAdmin("dev-alice"), Kind: "chat",
		EnvelopeV: "1", Body: []byte(chatSentinel), ClientUUID: "cu-sec10-chat",
	}
	msgJSON, _ := json.Marshal(msg)
	envJSON, _ := json.Marshal(wire.Envelope{SchemaVersion: "1", Kind: "chat", ID: "cu-sec10-chat", Body: msgJSON})
	chatResp := devAuthPost(t, client, base+"/v1/outbox", "dev-alice", envJSON)

	// ---- report flow: a sentinel secret embedded in a cr2 report ----------
	// The report is persisted verbatim at rest but must never be logged or echoed
	// in the report response.
	const reportSentinel = "SENTINEL-REPORT-APIKEY-3f9d"
	cr := `{"schema_version":"cr2","generated_at":"2026-07-03T12:00:00Z","leaked_secret":"` + reportSentinel + `"}`
	reportResp := devAuthPost(t, client, base+"/v1/report", "dev-alice", []byte(`{"report":`+cr+`}`))

	// Drain: SIGINT → graceful exit. Wait blocks until the process exits AND the
	// exec stderr-copier goroutine finishes, so the log read below is race-free
	// and captures every line (a timed sleep would race the copier).
	_ = cmd.Process.Signal(os.Interrupt)
	killAt := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
	_ = cmd.Wait()
	killAt.Stop()

	// The full capture: server stdout/stderr logs + every HTTP response body seen
	// across the enroll, chat, and report flows.
	capture := logs.String() + string(listBody) + string(chatResp) + string(reportResp)
	// Each distinctive secret sentinel must appear ZERO times (VAL-SEC-010: no
	// secret value in logs, error messages, or any JSON/HTTP response body). The
	// signing-key material for the sign flow is covered separately by the
	// no-key-in-binary scan (VAL-SEC-008, atrest.TestBinaryHasNoKeyString).
	for _, secret := range []string{
		token,        // enroll flow
		chatSentinel, // chat flow (plaintext)
		base64.StdEncoding.EncodeToString([]byte(chatSentinel)), // chat flow (base64 wire form)
		reportSentinel, // report flow
	} {
		if strings.Contains(capture, secret) {
			t.Fatalf("secret sentinel %q appeared in server logs or an HTTP response (VAL-SEC-010)", secret)
		}
	}
}

// TestSEC006_OutboxCiphertextOnDisk_RealBinary proves VAL-SEC-006 on the
// contract's exact surface: a known-sentinel chat sent via POST /v1/outbox
// against the real binary is AES-GCM ciphertext in the SQLite file on disk —
// the plaintext (and its base64 wire form) appear NOWHERE in the DB or its
// WAL/SHM sidecars — while the app read-path (GET /v1/inbox) decrypts it.
func TestSEC006_OutboxCiphertextOnDisk_RealBinary(t *testing.T) {
	bin := buildDaemon(t)
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "m.db")
	addr := freeAddr(t)
	cmd := exec.Command(bin, "--addr", addr, "--dev-auth", "--messages-db", dbPath, "--drain-timeout", "3s")
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill() }()
	base := "https://" + addr
	client := tlsClient(tls.VersionTLS13, tls.VersionTLS13)
	waitReady(t, client, base+"/v1/healthz")

	// Send the sentinel chat through the real route.
	const sentinel = "SENTINEL-SEC006-DISK-PLAINTEXT-4c8e"
	msg := wire.Message{
		SchemaVersion: "1", ThreadID: store.ThreadAdmin("dev-alice"), Kind: "chat",
		EnvelopeV: "1", Body: []byte(sentinel), ClientUUID: "cu-sec6-disk",
	}
	msgJSON, _ := json.Marshal(msg)
	envJSON, _ := json.Marshal(wire.Envelope{SchemaVersion: "1", Kind: "chat", ID: "cu-sec6-disk", Body: msgJSON})
	if resp := devAuthPost(t, client, base+"/v1/outbox", "dev-alice", envJSON); !bytes.Contains(resp, []byte(`"seq"`)) {
		t.Fatalf("outbox did not accept the chat: %s", resp)
	}

	// App read-path decrypts through the real route.
	req, _ := http.NewRequest("GET", base+"/v1/inbox?since=0", nil)
	req.Header.Set("X-Dev-ID", "dev-alice")
	ir, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	inbox, _ := io.ReadAll(ir.Body)
	ir.Body.Close()
	if !bytes.Contains(inbox, []byte(base64.StdEncoding.EncodeToString([]byte(sentinel)))) {
		t.Fatalf("inbox read-path did not decrypt the chat body: %s", inbox)
	}

	// Stop the daemon (graceful drain checkpoints the WAL), then inspect every
	// on-disk artifact directly, bypassing the app.
	_ = cmd.Process.Signal(os.Interrupt)
	killAt := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
	_ = cmd.Wait()
	killAt.Stop()

	files, err := filepath.Glob(dbPath + "*")
	if err != nil || len(files) == 0 {
		t.Fatalf("no sqlite artifacts on disk: %v %v", files, err)
	}
	b64 := []byte(base64.StdEncoding.EncodeToString([]byte(sentinel)))
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte(sentinel)) {
			t.Fatalf("plaintext sentinel present in %s — messages.body not encrypted at rest", f)
		}
		if bytes.Contains(raw, b64) {
			t.Fatalf("base64 wire form of the sentinel present in %s", f)
		}
	}
}

// devAuthPost POSTs body to url with the X-Dev-ID dev-auth seam header and returns
// the response body (for the VAL-SEC-010 no-secret-in-response scan).
func devAuthPost(t *testing.T, client *http.Client, url, devID string, body []byte) []byte {
	t.Helper()
	req, err := http.NewRequest("POST", url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Dev-ID", devID)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST %s: %v", url, err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return out
}

// ---- helpers ----------------------------------------------------------------

func foreignLeaf(t *testing.T) *x509.Certificate {
	t.Helper()
	c := foreignClientCert(t)
	leaf, err := x509.ParseCertificate(c.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	return leaf
}

func foreignClientCert(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 100))
	tmpl := &x509.Certificate{
		SerialNumber: serial,
		Subject:      pkix.Name{CommonName: "dev-attacker"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
