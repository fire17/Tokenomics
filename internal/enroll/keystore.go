package enroll

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"tokenomics/internal/keystore"
)

// marshalIdentityMeta renders the persisted identity.json (dev_id + version_floor
// + server_spki; the cert/key PEMs are json:"-" and live elsewhere).
func marshalIdentityMeta(id *Identity) ([]byte, error) {
	return json.MarshalIndent(id, "", "  ")
}

// KeyService is the OS-keyring service name under which the agent device private
// key is stored (account = dev_id). Public material (cert, CA) stays on disk.
const KeyService = "tokenomics-agent-key"

// keyFileName is the 0600 fallback file for the private key when no OS keychain
// is available (VAL-SEC-019).
const keyFileName = "dev.key"

// SaveSecure persists the identity, storing the PRIVATE KEY in the OS keychain
// when one is available (macOS Keychain / DPAPI / Secret Service via the keystore
// seam) and otherwise falling back to a 0600 file with a visible warning through
// warnf (VAL-SEC-019, ADR-19). Public material (dev.crt, ca.crt, identity.json)
// is always written to dir as files. It returns whether the keychain was used.
//
// The private key is NEVER written world-readable: keychain (no plaintext file)
// or 0600 file. When the keychain path is taken, any pre-existing plaintext
// dev.key is removed so the secret does not linger on disk.
func (id *Identity) SaveSecure(dir string, kc keystore.Keychain, warnf func(string)) (usedKeychain bool, err error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return false, err
	}
	// Public material as files.
	pub := []struct {
		name string
		data []byte
	}{
		{"dev.crt", id.CertPEM},
		{"ca.crt", id.CAPEM},
	}
	for _, w := range pub {
		if len(w.data) == 0 {
			continue
		}
		if err := os.WriteFile(filepath.Join(dir, w.name), w.data, 0o600); err != nil {
			return false, err
		}
	}

	keyPath := filepath.Join(dir, keyFileName)
	if kc != nil && kc.Available() && len(id.KeyPEM) > 0 && id.DevID != "" {
		if err := kc.Set(KeyService, id.DevID, id.KeyPEM); err != nil {
			return false, fmt.Errorf("enroll: store key in keychain: %w", err)
		}
		// Remove any stale plaintext key file so the secret lives only in the keychain.
		_ = os.Remove(keyPath)
		usedKeychain = true
	} else if len(id.KeyPEM) > 0 {
		if warnf != nil {
			warnf("no OS keychain available — storing the device private key in a 0600 file (" + keyPath + "); this is the fallback path")
		}
		if err := os.WriteFile(keyPath, id.KeyPEM, 0o600); err != nil {
			return false, err
		}
	}

	meta, _ := marshalIdentityMeta(id)
	if err := os.WriteFile(filepath.Join(dir, "identity.json"), meta, 0o600); err != nil {
		return usedKeychain, err
	}
	return usedKeychain, nil
}

// LoadKey returns the device private key PEM for devID, preferring the OS
// keychain and falling back to the 0600 dev.key file in dir.
func LoadKey(dir, devID string, kc keystore.Keychain) ([]byte, error) {
	if kc != nil && kc.Available() && devID != "" {
		if key, err := kc.Get(KeyService, devID); err == nil {
			return key, nil
		}
	}
	return os.ReadFile(filepath.Join(dir, keyFileName))
}
