package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"log/slog"
	"math/big"
	"strings"
	"testing"

	"tokenomics/internal/atrest"
	"tokenomics/internal/ca"
	"tokenomics/internal/keystore"
	"tokenomics/internal/store"
)

// TestIsLoopbackAddr pins the dev-seam bind guard: only genuine loopback binds
// are allowed; bare/wildcard hosts and DNS names are refused (FIX 1).
func TestIsLoopbackAddr(t *testing.T) {
	tests := []struct {
		name    string
		addr    string
		want    bool
		wantErr bool
	}{
		{"ipv4 loopback", "127.0.0.1:8443", true, false},
		{"ipv4 loopback other octet", "127.9.9.9:8443", true, false},
		{"ipv6 loopback", "[::1]:8443", true, false},
		{"localhost", "localhost:8443", true, false},
		{"wildcard ipv4", "0.0.0.0:8443", false, false},
		{"bare port", ":8443", false, false},
		{"wildcard ipv6", "[::]:8443", false, false},
		{"lan ip", "192.168.1.10:8443", false, false},
		{"dns name", "corp.example.com:8443", false, false},
		{"not host:port", "nonsense", false, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := isLoopbackAddr(tt.addr)
			if (err != nil) != tt.wantErr {
				t.Fatalf("isLoopbackAddr(%q) err = %v, wantErr %v", tt.addr, err, tt.wantErr)
			}
			if err == nil && got != tt.want {
				t.Fatalf("isLoopbackAddr(%q) = %v, want %v", tt.addr, got, tt.want)
			}
		})
	}
}

// TestResolveAtRestKeyFailClosed proves the at-rest key fallback is fail-closed
// outside a dev seam: no env + no keyring + devSeam=false must error; with a dev
// seam the same conditions yield an ephemeral key; env and keyring paths resolve
// regardless of the seam (FIX 3).
func TestResolveAtRestKeyFailClosed(t *testing.T) {
	validHexKey := strings.Repeat("ab", atrest.KeyBytes) // 32 bytes as hex

	tests := []struct {
		name       string
		envKey     string
		keychainOn bool
		devSeam    bool
		wantSource string
		wantErr    bool
	}{
		{"no key, no dev seam -> fatal", "", false, false, "", true},
		{"no key, dev seam -> ephemeral", "", false, true, "ephemeral", false},
		{"env key wins without dev seam", validHexKey, false, false, "env", false},
		{"keyring mints without dev seam", "", true, false, "keyring", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv(atrest.EnvKeyVar, tt.envKey)
			kc := keystore.NewMemory()
			kc.Off = !tt.keychainOn

			key, src, err := resolveAtRestKey(context.Background(), kc, tt.devSeam)
			if (err != nil) != tt.wantErr {
				t.Fatalf("resolveAtRestKey err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if src != tt.wantSource {
				t.Fatalf("source = %q, want %q", src, tt.wantSource)
			}
			if len(key) != atrest.KeyBytes {
				t.Fatalf("key len = %d, want %d", len(key), atrest.KeyBytes)
			}
		})
	}
}

// denyErrStore embeds store.Store and forces IsCertDenylisted to fail, so the
// fail-open observability path can be exercised. Only IsCertDenylisted is called
// by denylistVerifier, so the embedded nil Store is never dereferenced.
type denyErrStore struct {
	store.Store
	err error
}

func (d denyErrStore) IsCertDenylisted(context.Context, string) (bool, error) {
	return false, d.err
}

// connState wraps a leaf cert as a handshake state carrying one peer certificate.
func connState(leaf *x509.Certificate) tls.ConnectionState {
	return tls.ConnectionState{PeerCertificates: []*x509.Certificate{leaf}}
}

// TestDenylistVerifierFailOpenLogs proves the handshake denylist check fails open
// on a store fault but logs the CN + serial + error rather than swallowing it
// (FIX 2, handshake site).
func TestDenylistVerifierFailOpenLogs(t *testing.T) {
	var buf bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&buf, nil))

	st := denyErrStore{err: context.DeadlineExceeded}
	cert := &x509.Certificate{
		SerialNumber: big.NewInt(0x0abc1234),
		Subject:      pkix.Name{CommonName: "dev-revoked-cn"},
	}
	verify := denylistVerifier(st, logger)

	// A store fault must NOT fail the handshake (fail-open).
	if err := verify(connState(cert)); err != nil {
		t.Fatalf("verify returned %v, want nil (fail-open on store fault)", err)
	}
	out := buf.String()
	for _, want := range []string{"denylist lookup failed", "dev-revoked-cn", ca.SerialHex(cert)} {
		if !strings.Contains(out, want) {
			t.Fatalf("log %q missing %q", out, want)
		}
	}
}
