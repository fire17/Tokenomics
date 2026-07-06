package main

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"tokenomics/internal/ca"
	"tokenomics/internal/enroll"
	"tokenomics/internal/server"
	"tokenomics/internal/store"
)

// buildTokenomics builds the real tokenomics CLI once per test.
func buildTokenomics(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "tokenomics")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// enrollTestServer stands up a real enroll-capable server behind TLS that requests
// client certs, returning it plus its SPKI pin.
func enrollTestServer(t *testing.T) (*httptest.Server, *store.Memory, string) {
	t.Helper()
	m, err := store.New()
	if err != nil {
		t.Fatal(err)
	}
	c, err := ca.New()
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(server.Config{Store: m, Auth: server.HeaderAuth, CA: c, ServerSPKI: "x"})
	ts := httptest.NewUnstartedServer(srv.Handler())
	ts.TLS = &tls.Config{ClientAuth: tls.RequestClientCert, MinVersion: tls.VersionTLS12}
	ts.StartTLS()
	t.Cleanup(ts.Close)
	return ts, m, ca.SPKISHA256(ts.Certificate())
}

func seedToken(t *testing.T, m *store.Memory, plaintext string) {
	t.Helper()
	sum := sha256.Sum256([]byte(plaintext))
	if _, err := m.CreateEnrollToken(context.Background(), "cli", hex.EncodeToString(sum[:]), time.Now().Add(time.Hour), "admin"); err != nil {
		t.Fatal(err)
	}
}

// TestAgentEnrollCLI_MatchingPinSucceeds drives the REAL `tokenomics agent enroll`
// verb against a real server with the correct out-of-band SPKI pin and asserts it
// enrolls and persists the identity 0600 (VAL-ENROLL-003 matching-pin case).
func TestAgentEnrollCLI_MatchingPinSucceeds(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and launches the real CLI")
	}
	if runtime.GOOS == "windows" {
		t.Skip("file-mode semantics differ on windows")
	}
	bin := buildTokenomics(t)
	ts, m, pin := enrollTestServer(t)
	seedToken(t, m, "cli-token-1")
	outDir := filepath.Join(t.TempDir(), "agent")

	cmd := exec.Command(bin, "agent", "enroll",
		"--token", "cli-token-1", "--server", ts.URL, "--pin", pin, "--name", "cli-box", "--dir", outDir)
	// Force the 0600-file key path so this VAL-ENROLL-005 check is host-independent
	// (the keychain path is proven separately by the VAL-SEC-019 tests).
	cmd.Env = append(os.Environ(), "TOKENOMICS_NO_KEYCHAIN=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("enroll failed: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "dev_id=") {
		t.Fatalf("output missing dev_id: %s", out)
	}
	// Identity persisted, cert/key 0600.
	for _, f := range []string{"dev.crt", "dev.key", "identity.json"} {
		fi, err := os.Stat(filepath.Join(outDir, f))
		if err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %v, want 0600", f, fi.Mode().Perm())
		}
	}
	// The saved identity loads and carries the server-authoritative dev_id.
	id, err := enroll.Load(outDir)
	if err != nil {
		t.Fatal(err)
	}
	if id.DevID == "" {
		t.Fatal("persisted identity has no dev_id")
	}
}

// TestAgentEnrollCLI_PinMismatchAbortsBeforeTokenSent points the CLI at a ROGUE
// server presenting a different leaf/SPKI than --pin and asserts enroll aborts
// with a pin error AND the rogue server never receives the token bytes
// (VAL-ENROLL-003 mismatch case; no trust-on-first-use).
func TestAgentEnrollCLI_PinMismatchAbortsBeforeTokenSent(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds and launches the real CLI")
	}
	bin := buildTokenomics(t)

	var hits int32
	rogue := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1) // any request reaching here means the token was transmitted
		w.WriteHeader(200)
	}))
	defer rogue.Close()

	cmd := exec.Command(bin, "agent", "enroll",
		"--token", "super-secret-token", "--server", rogue.URL,
		"--pin", "Zm9vYmFyZm9vYmFyZm9vYmFyZm9vYmFyZm9vYmFyMDA=", "--dir", t.TempDir())
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("enroll succeeded despite pin mismatch: %s", out)
	}
	if n := atomic.LoadInt32(&hits); n != 0 {
		t.Fatalf("rogue server received %d requests — the token was transmitted despite the pin mismatch", n)
	}
	low := strings.ToLower(string(out))
	if !strings.Contains(low, "pin") && !strings.Contains(low, "spki") && !strings.Contains(low, "certificate") {
		t.Fatalf("expected a pin/SPKI error, got: %s", out)
	}
}

// TestAgentEnrollCLI_RequiresPin asserts the verb refuses to run without --pin
// (no TOFU): the token is never even dialed out.
func TestAgentEnrollCLI_RequiresPin(t *testing.T) {
	if testing.Short() {
		t.Skip("integration: builds the real CLI")
	}
	bin := buildTokenomics(t)
	cmd := exec.Command(bin, "agent", "enroll", "--token", "t", "--server", "https://example.invalid")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("enroll without --pin succeeded: %s", out)
	}
	if !strings.Contains(string(out), "pin") {
		t.Fatalf("expected a --pin required error, got: %s", out)
	}
}
