package main

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/store"
)

// runCeremony invokes the offline sign ceremony with args, capturing stdout.
func runCeremony(t *testing.T, args ...string) (string, int) {
	t.Helper()
	out, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatalf("temp: %v", err)
	}
	defer out.Close()
	errf, _ := os.CreateTemp(t.TempDir(), "err")
	defer errf.Close()
	code := runSignCeremony(args, out, errf)
	b, _ := os.ReadFile(out.Name())
	return string(b), code
}

// kv extracts the value of a `key=value` line from ceremony output.
func kv(t *testing.T, out, key string) string {
	t.Helper()
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, key+"=") {
			return strings.TrimPrefix(line, key+"=")
		}
	}
	t.Fatalf("key %q not found in output: %s", key, out)
	return ""
}

// VAL-SIGN-003: the air-gapped `tokenomicsd sign` subcommand exists as a SEPARATE
// offline entry point that produces detached ROOT signatures without the server
// process. keygen mints a root key; release signs the canonical release message;
// the detached signature verifies against the root public key.
func TestSignCeremony_OfflineDetachedRootSig(t *testing.T) {
	// keygen (offline; no server).
	out, code := runCeremony(t, "keygen")
	if code != 0 {
		t.Fatalf("keygen exit = %d", code)
	}
	seedHex := kv(t, out, "root_seed_hex")
	pubB64 := kv(t, out, "root_pub_b64")
	pubBytes, err := base64.StdEncoding.DecodeString(pubB64)
	if err != nil {
		t.Fatalf("pub not base64: %v", err)
	}

	// Persist the ROOT seed to a file (as an operator would, kept OFFLINE).
	keyPath := filepath.Join(t.TempDir(), "root.key")
	if err := os.WriteFile(keyPath, []byte(seedHex), 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}

	// Sign a release — a detached ROOT signature over version|sha256|ring.
	out, code = runCeremony(t, "release", "--root-key", keyPath, "--version", "1.6.0", "--sha", "abc123sha", "--ring", "stable")
	if code != 0 {
		t.Fatalf("sign release exit = %d", code)
	}
	sig, err := base64.StdEncoding.DecodeString(kv(t, out, "release_sig_b64"))
	if err != nil {
		t.Fatalf("sig not base64: %v", err)
	}

	// The detached signature verifies against the ROOT public key over the SAME
	// canonical message the agent's sign.VerifyRelease checks.
	msg := store.ReleaseSigMessage("1.6.0", "abc123sha", "stable")
	if !ed25519.Verify(ed25519.PublicKey(pubBytes), msg, sig) {
		t.Fatal("detached ceremony signature does not verify against the root pub")
	}
	// A tampered message must NOT verify (the sig binds the exact release identity).
	if ed25519.Verify(ed25519.PublicKey(pubBytes), store.ReleaseSigMessage("9.9.9", "abc123sha", "stable"), sig) {
		t.Fatal("signature verified a different release version")
	}
}

// VAL-SIGN-003: the ROOT private key never resides on the server host. The server
// package mints/loads NO ed25519 key material (no NewKeyFromSeed / GenerateKey):
// its signing identity is the injected online SUB-KEY (sign.Signer) and it holds
// only the ROOT PUBLIC key (RootPub). The ROOT private key exists only in the
// separate offline `sign` ceremony.
func TestSign003_ServerHasNoRootPrivateKey(t *testing.T) {
	dir := "../../internal/server"
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read server dir: %v", err)
	}
	banned := []string{"NewKeyFromSeed", "ed25519.GenerateKey"}
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatalf("read %s: %v", name, err)
		}
		for _, b := range banned {
			if strings.Contains(string(src), b) {
				t.Fatalf("server file %s mints ed25519 key material (%q) — a root key must never be constructable on the server host", name, b)
			}
		}
	}

	// The offline ceremony entry point exists (a separate file, not the server).
	if _, err := os.Stat("sign.go"); err != nil {
		t.Fatalf("offline sign ceremony entry point missing: %v", err)
	}
}
