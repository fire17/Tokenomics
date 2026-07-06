package keystore

import (
	"errors"
	"testing"
)

// TestMemoryRoundTrip exercises the in-memory fake keychain used to drive the
// keychain code paths deterministically in higher-level tests.
func TestMemoryRoundTrip(t *testing.T) {
	m := NewMemory()
	if !m.Available() {
		t.Fatal("fresh memory keychain should be available")
	}
	if err := m.Set("svc", "acct", []byte("secret")); err != nil {
		t.Fatal(err)
	}
	got, err := m.Get("svc", "acct")
	if err != nil || string(got) != "secret" {
		t.Fatalf("get: %v %q", err, got)
	}
	if _, err := m.Get("svc", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing account: want ErrNotFound, got %v", err)
	}
	if err := m.Delete("svc", "acct"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get("svc", "acct"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after delete: want ErrNotFound, got %v", err)
	}
}

// TestMemoryOffUnavailable simulates a host with no keychain: every op reports
// ErrUnavailable so the caller takes the 0600-file fallback.
func TestMemoryOffUnavailable(t *testing.T) {
	m := &Memory{Off: true}
	if m.Available() {
		t.Fatal("Off keychain must report unavailable")
	}
	if err := m.Set("s", "a", []byte("x")); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("set on off: %v", err)
	}
	if _, err := m.Get("s", "a"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("get on off: %v", err)
	}
}
