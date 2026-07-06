package keystore

import (
	"bytes"
	"errors"
	"os/exec"
	"runtime"
	"strings"
)

// ErrNotFound means the requested secret is not in the keychain.
var ErrNotFound = errors.New("keystore: secret not found")

// ErrUnavailable means no OS keychain is usable on this platform/host, so the
// caller must use the 0600-file fallback.
var ErrUnavailable = errors.New("keystore: no OS keychain available")

// Keychain is the OS-secret store. The zero value uses the host default; tests
// inject a fake via the Provider interface instead.
type Keychain interface {
	Available() bool
	Get(service, account string) ([]byte, error)
	Set(service, account string, secret []byte) error
	Delete(service, account string) error
}

// Default returns the host keychain implementation (macOS `security` today;
// other platforms report Available()=false until their backend is wired).
func Default() Keychain { return osKeychain{} }

// osKeychain is the real macOS Keychain backend via the `security` CLI.
type osKeychain struct{}

func (osKeychain) Available() bool {
	if runtime.GOOS != "darwin" {
		return false
	}
	_, err := exec.LookPath("security")
	return err == nil
}

func (k osKeychain) Get(service, account string) ([]byte, error) {
	if !k.Available() {
		return nil, ErrUnavailable
	}
	// -w prints the password only; generic passwords hold arbitrary secret bytes.
	cmd := exec.Command("security", "find-generic-password", "-s", service, "-a", account, "-w")
	var out, errb bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		if strings.Contains(errb.String(), "could not be found") {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return bytes.TrimRight(out.Bytes(), "\n"), nil
}

func (k osKeychain) Set(service, account string, secret []byte) error {
	if !k.Available() {
		return ErrUnavailable
	}
	// -U updates an existing item in place; -w takes the secret value.
	cmd := exec.Command("security", "add-generic-password", "-U",
		"-s", service, "-a", account, "-w", string(secret))
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		return errors.New("keystore: security add-generic-password: " + strings.TrimSpace(errb.String()))
	}
	return nil
}

func (k osKeychain) Delete(service, account string) error {
	if !k.Available() {
		return ErrUnavailable
	}
	cmd := exec.Command("security", "delete-generic-password", "-s", service, "-a", account)
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		if strings.Contains(errb.String(), "could not be found") {
			return ErrNotFound
		}
		return errors.New("keystore: security delete-generic-password: " + strings.TrimSpace(errb.String()))
	}
	return nil
}

// Memory is an in-process fake Keychain for tests — an injected "keychain is
// present" backend so the keychain code path is exercised deterministically
// without touching the host's real keychain.
type Memory struct {
	items map[string][]byte
	Off   bool // when true, Available() reports false (simulate no-keychain host)
}

// NewMemory builds an available in-memory keychain.
func NewMemory() *Memory { return &Memory{items: map[string][]byte{}} }

// Available reports whether this fake keychain is present (false when Off is set).
func (m *Memory) Available() bool { return !m.Off }

// Get returns a copy of the secret stored for the service/account pair, or
// ErrNotFound if none is stored (ErrUnavailable when Off).
func (m *Memory) Get(service, account string) ([]byte, error) {
	if m.Off {
		return nil, ErrUnavailable
	}
	v, ok := m.items[service+"\x00"+account]
	if !ok {
		return nil, ErrNotFound
	}
	out := make([]byte, len(v))
	copy(out, v)
	return out, nil
}

// Set stores a copy of secret under the service/account pair (ErrUnavailable when Off).
func (m *Memory) Set(service, account string, secret []byte) error {
	if m.Off {
		return ErrUnavailable
	}
	if m.items == nil {
		m.items = map[string][]byte{}
	}
	cp := make([]byte, len(secret))
	copy(cp, secret)
	m.items[service+"\x00"+account] = cp
	return nil
}

// Delete removes any secret stored under the service/account pair (ErrUnavailable when Off).
func (m *Memory) Delete(service, account string) error {
	if m.Off {
		return ErrUnavailable
	}
	delete(m.items, service+"\x00"+account)
	return nil
}
