package enroll

import (
	"os"
	"path/filepath"
	"testing"

	"tokenomics/internal/keystore"
)

func sampleIdentity() *Identity {
	return &Identity{
		DevID:      "dev-abc123",
		CertPEM:    []byte("-----BEGIN CERTIFICATE-----\nMOCK\n-----END CERTIFICATE-----\n"),
		KeyPEM:     []byte("-----BEGIN PRIVATE KEY-----\nSECRETKEYMATERIAL\n-----END PRIVATE KEY-----\n"),
		CAPEM:      []byte("-----BEGIN CERTIFICATE-----\nCA\n-----END CERTIFICATE-----\n"),
		ServerSPKI: "pin==",
	}
}

// TestSaveSecure_KeychainPath proves that when an OS keychain is available the
// device private key goes into the keychain and NO plaintext key file is written
// (VAL-SEC-019 keychain path). Public material (cert/ca/identity.json) is 0600.
func TestSaveSecure_KeychainPath(t *testing.T) {
	dir := t.TempDir()
	kc := keystore.NewMemory()
	id := sampleIdentity()

	used, err := id.SaveSecure(dir, kc, func(string) { t.Fatal("warned on keychain path") })
	if err != nil {
		t.Fatal(err)
	}
	if !used {
		t.Fatal("expected keychain to be used")
	}
	// No plaintext key file on disk.
	if _, err := os.Stat(filepath.Join(dir, keyFileName)); !os.IsNotExist(err) {
		t.Fatalf("dev.key must NOT exist on the keychain path (err=%v)", err)
	}
	// Key is retrievable from the keychain.
	got, err := kc.Get(KeyService, id.DevID)
	if err != nil || string(got) != string(id.KeyPEM) {
		t.Fatalf("key not in keychain: %v", err)
	}
	// Public material present + 0600.
	for _, f := range []string{"dev.crt", "ca.crt", "identity.json"} {
		fi, err := os.Stat(filepath.Join(dir, f))
		if err != nil {
			t.Fatalf("missing %s: %v", f, err)
		}
		if fi.Mode().Perm() != 0o600 {
			t.Fatalf("%s mode = %v want 0600", f, fi.Mode().Perm())
		}
	}
}

// TestSaveSecure_FileFallbackWarns proves that with no keychain the key falls back
// to a 0600 file AND a visible warning is emitted (VAL-SEC-019 fallback path). The
// key is never world-readable.
func TestSaveSecure_FileFallbackWarns(t *testing.T) {
	dir := t.TempDir()
	kc := &keystore.Memory{Off: true} // simulate a host with no keychain
	id := sampleIdentity()

	var warned string
	used, err := id.SaveSecure(dir, kc, func(m string) { warned = m })
	if err != nil {
		t.Fatal(err)
	}
	if used {
		t.Fatal("keychain reported unavailable but was used")
	}
	if warned == "" {
		t.Fatal("no warning emitted on the 0600-file fallback path")
	}
	fi, err := os.Stat(filepath.Join(dir, keyFileName))
	if err != nil {
		t.Fatalf("dev.key missing on fallback: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("dev.key mode = %v want 0600 (never world-readable)", fi.Mode().Perm())
	}
	// LoadKey reads it back.
	got, err := LoadKey(dir, id.DevID, kc)
	if err != nil || string(got) != string(id.KeyPEM) {
		t.Fatalf("LoadKey fallback: %v", err)
	}
}

// TestSaveSecure_NilKeychainFallback proves a nil keychain (the TOKENOMICS_NO_KEYCHAIN
// opt-out) also takes the 0600-file path with a warning.
func TestSaveSecure_NilKeychainFallback(t *testing.T) {
	dir := t.TempDir()
	id := sampleIdentity()
	var warned bool
	used, err := id.SaveSecure(dir, nil, func(string) { warned = true })
	if err != nil {
		t.Fatal(err)
	}
	if used || !warned {
		t.Fatalf("nil keychain should fall back+warn: used=%v warned=%v", used, warned)
	}
	if _, err := os.Stat(filepath.Join(dir, keyFileName)); err != nil {
		t.Fatalf("dev.key missing: %v", err)
	}
}
