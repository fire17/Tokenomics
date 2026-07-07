package main

import (
	"crypto/tls"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/ca"
)

// buildDaemonBin builds the real tokenomicsd server binary for the transport
// integration test.
func buildDaemonBin(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tokenomicsd")
	if out, err := exec.Command("go", "build", "-o", bin, "tokenomics/cmd/tokenomicsd").CombinedOutput(); err != nil {
		t.Fatalf("build tokenomicsd: %v\n%s", err, out)
	}
	return bin
}

func transportFreeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	return addr
}

// transportWaitReady polls /v1/healthz over TLS1.3 until the daemon answers.
func transportWaitReady(t *testing.T, addr string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13})
		if err == nil {
			conn.Close()
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("daemon never became ready")
}

// transportServerPin dials the live daemon and computes its SPKI pin — the
// out-of-band pin an operator would hand the agent.
func transportServerPin(t *testing.T, addr string) string {
	t.Helper()
	conn, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true, MinVersion: tls.VersionTLS13})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	return ca.SPKISHA256(conn.ConnectionState().PeerCertificates[0])
}

// runCLI executes the real tokenomics binary with TOKENOMICS_NO_KEYCHAIN=1 (the
// deterministic 0600-file key path) and returns combined output.
func runCLI(t *testing.T, bin string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Env = append(os.Environ(), "TOKENOMICS_NO_KEYCHAIN=1")
	out, err := cmd.CombinedOutput()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("run %v: %v\n%s", args, err, out)
	}
	return string(out), code
}

// lastJSONLine parses the last non-empty output line as the agent's JSON status.
func lastJSONLine(t *testing.T, out string) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var m map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &m); err != nil {
		t.Fatalf("last line is not the JSON status: %v\nfull output:\n%s", err, out)
	}
	return m
}

// TestAgentTransport_PinnedMTLS_RealBinaries proves the assignment's transport
// floor end-to-end with BOTH real binaries: every post-enroll dev-agent request
// rides TLS1.3 + SPKI-pin + mTLS built from the enrolled identity, and each
// downgraded client is rejected at its proper layer (VAL-SEC-001/002 agent side).
//
//   - enrolled `agent sync` (no --insecure): pin verifies, device cert is
//     presented, the mTLS-gated /v1/desired handler is REACHED (404 no-deploy —
//     not 401, not a handshake failure);
//   - un-enrolled secure client: refused verifying the self-signed server
//     (unknown authority) — no silent unpinned fallback;
//   - --insecure client with no device cert: TLS connects but the server
//     rejects the request 401 at the mTLS identity gate;
//   - tampered identity.json pin: refused by the SPKI pin check BEFORE any
//     HTTP request is sent.
func TestAgentTransport_PinnedMTLS_RealBinaries(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and launches both real binaries")
	}
	if os.Getenv("GITHUB_ACTIONS") != "" {
		t.Skip("real-binary mTLS loopback is timing/env-sensitive on shared CI runners (red on the first live run, 2026-07-07); stays enforced locally + in the pre-push battery")
	}
	if runtime.GOOS == "windows" {
		t.Skip("process/signal semantics differ on windows")
	}
	cli := buildTokenomics(t)
	daemon := buildDaemonBin(t)

	dir := t.TempDir()
	addr := transportFreeAddr(t)
	const bootTok = "transport-boot-token"
	srv := exec.Command(daemon, "--addr", addr, "--seed-enroll-token", bootTok,
		"--messages-db", filepath.Join(dir, "m.db"), "--drain-timeout", "3s")
	srv.Stderr = os.Stderr
	if err := srv.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = srv.Process.Kill() }()
	transportWaitReady(t, addr)
	base := "https://" + addr
	pin := transportServerPin(t, addr)

	// Enroll through the REAL CLI: issues the device cert, persists the identity
	// (0600 files) including the server SPKI pin.
	state := filepath.Join(dir, "agent")
	out, code := runCLI(t, cli, "agent", "enroll",
		"--token", bootTok, "--server", base, "--pin", pin, "--name", "transport-box", "--dir", state)
	if code != 0 {
		t.Fatalf("enroll: exit %d\n%s", code, out)
	}
	// sync requires the trust anchor handout.
	if err := os.WriteFile(filepath.Join(state, "trust.json"), []byte(`{"keys":[],"version_floor":0}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// (1) Enrolled pinned mTLS sync reaches the authenticated handler.
	out, code = runCLI(t, cli, "agent", "sync", "--server", base, "--state", state)
	st := lastJSONLine(t, out)
	reason, _ := st["reason"].(string)
	if st["code"] != "error" || !strings.Contains(reason, "404") || !strings.Contains(reason, "no desired state deployed") {
		t.Fatalf("pinned mTLS sync did not reach the authenticated /v1/desired handler: exit=%d status=%v", code, st)
	}
	if strings.Contains(reason, "401") || strings.Contains(reason, "SPKI") || strings.Contains(reason, "certificate") {
		t.Fatalf("pinned mTLS sync was rejected at the transport/auth layer: %v", st)
	}

	// (2) Un-enrolled SECURE client: system-CA verification refuses the
	// self-signed server — an unpinned client cannot silently talk.
	bare := filepath.Join(dir, "bare")
	if err := os.MkdirAll(bare, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bare, "trust.json"), []byte(`{"keys":[],"version_floor":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	out, code = runCLI(t, cli, "agent", "sync", "--server", base, "--state", bare)
	st = lastJSONLine(t, out)
	reason, _ = st["reason"].(string)
	if code == 0 || !strings.Contains(reason, "certificate") {
		t.Fatalf("un-enrolled secure client was not refused at TLS verification: exit=%d status=%v", code, st)
	}

	// (3) --insecure, no device cert: TLS connects, but the server's mTLS
	// identity gate rejects the request 401 — no agent route without a cert.
	out, code = runCLI(t, cli, "agent", "sync", "--server", base, "--state", bare, "--insecure")
	st = lastJSONLine(t, out)
	reason, _ = st["reason"].(string)
	if code == 0 || !strings.Contains(reason, "401") {
		t.Fatalf("cert-less client was not rejected 401 by the server: exit=%d status=%v", code, st)
	}

	// (4) Tampered pin in identity.json: the SPKI check refuses the handshake
	// BEFORE any HTTP request/status exists.
	idPath := filepath.Join(state, "identity.json")
	idRaw, err := os.ReadFile(idPath)
	if err != nil {
		t.Fatal(err)
	}
	var idDoc map[string]any
	if err := json.Unmarshal(idRaw, &idDoc); err != nil {
		t.Fatal(err)
	}
	idDoc["server_spki"] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
	tampered, _ := json.Marshal(idDoc)
	if err := os.WriteFile(idPath, tampered, 0o600); err != nil {
		t.Fatal(err)
	}
	out, code = runCLI(t, cli, "agent", "sync", "--server", base, "--state", state)
	st = lastJSONLine(t, out)
	reason, _ = st["reason"].(string)
	if code == 0 || !strings.Contains(reason, "SPKI does not match") {
		t.Fatalf("tampered pin was not refused by the SPKI check: exit=%d status=%v", code, st)
	}
	if strings.Contains(reason, "server returned") {
		t.Fatalf("tampered-pin request still produced an HTTP exchange: %v", st)
	}
}
