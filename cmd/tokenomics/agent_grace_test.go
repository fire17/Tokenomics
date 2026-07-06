package main

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// writeDevCert writes a dev.crt into dir whose NotAfter is `expiry`.
func writeDevCert(t *testing.T, dir string, expiry time.Time) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(42),
		Subject:      pkix.Name{CommonName: "dev-grace"},
		NotBefore:    expiry.Add(-30 * 24 * time.Hour),
		NotAfter:     expiry,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	if err := os.WriteFile(filepath.Join(dir, "dev.crt"), pemBytes, 0o600); err != nil {
		t.Fatal(err)
	}
}

// countingServer serves /v1/desired and counts every request it receives so a
// "read-only-local" state (zero server contact) is provable.
func countingServer(t *testing.T) (*httptest.Server, *atomic.Int64) {
	var n atomic.Int64
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		// Minimal 304 so a within-grace sync completes cleanly (no valid unit needed).
		w.WriteHeader(http.StatusNotModified)
	}))
	t.Cleanup(ts.Close)
	return ts, &n
}

// TestSEC005_ReadOnlyLocalPastGrace proves that past not_after + 7d the agent
// makes ZERO authenticated server contact (read-only-local), while within grace it
// still contacts the server (VAL-SEC-005).
func TestSEC005_ReadOnlyLocalPastGrace(t *testing.T) {
	// Cert expired at a fixed instant.
	expiry := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)

	// ---- Past grace: not_after + 7d + 1h ----------------------------------
	t.Run("past_grace_no_push", func(t *testing.T) {
		dir := t.TempDir()
		writeDevCert(t, dir, expiry)
		writeTrust(t, dir, pinnedTrust(pubOnly(), pubOnly(), 1), 1)
		ts, count := countingServer(t)

		t.Setenv("TOKENOMICS_NOW", expiry.Add(7*24*time.Hour+time.Hour).Format(time.RFC3339))
		outF, _ := os.CreateTemp(t.TempDir(), "out")
		errF, _ := os.CreateTemp(t.TempDir(), "err")
		defer outF.Close()
		defer errF.Close()

		code := runAgentSync([]string{"--server", ts.URL, "--state", dir}, outF, errF)
		if code != 0 {
			t.Fatalf("read-only-local should exit 0, got %d", code)
		}
		if got := count.Load(); got != 0 {
			t.Fatalf("past grace made %d server requests — must be read-only-local (0)", got)
		}
		ob, _ := os.ReadFile(outF.Name())
		var status map[string]any
		_ = json.Unmarshal(ob, &status)
		if status["code"] != "read-only-local" {
			t.Fatalf("code = %v, want read-only-local (out=%s)", status["code"], ob)
		}
		if status["pushed"] != false {
			t.Fatalf("pushed should be false, got %v", status["pushed"])
		}
	})

	// ---- Within grace: cert expired but < 7d ago → still contacts server --
	t.Run("within_grace_contacts_server", func(t *testing.T) {
		dir := t.TempDir()
		writeDevCert(t, dir, expiry)
		writeTrust(t, dir, pinnedTrust(pubOnly(), pubOnly(), 1), 1)
		ts, count := countingServer(t)

		t.Setenv("TOKENOMICS_NOW", expiry.Add(3*24*time.Hour).Format(time.RFC3339)) // 3d < 7d grace
		outF, _ := os.CreateTemp(t.TempDir(), "out")
		errF, _ := os.CreateTemp(t.TempDir(), "err")
		defer outF.Close()
		defer errF.Close()

		_ = runAgentSync([]string{"--server", ts.URL, "--state", dir}, outF, errF)
		if got := count.Load(); got == 0 {
			t.Fatal("within grace made 0 server requests — should still sync/push")
		}
	})
}

// pubOnly returns a throwaway ed25519 public key for trust.json seeding (the
// grace gate fires before signature verification, so the keys are unused here).
func pubOnly() ed25519.PublicKey {
	pub, _ := syncKey(0x55)
	return pub
}
