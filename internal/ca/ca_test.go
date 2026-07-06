package ca

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"testing"
	"time"
)

func seed() []byte {
	s := make([]byte, ed25519.SeedSize)
	for i := range s {
		s[i] = byte(i + 1)
	}
	return s
}

func devKey(t *testing.T) ed25519.PublicKey {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub
}

func TestIssueAndVerify(t *testing.T) {
	c, err := NewFromSeed(seed())
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	pub := devKey(t)
	certPEM, serial, notAfter, err := c.Issue(pub, "dev-abc123", 30, now)
	if err != nil {
		t.Fatal(err)
	}
	if serial == "" {
		t.Fatal("empty serial")
	}
	if want := now.Add(30 * 24 * time.Hour); !notAfter.Equal(want) {
		t.Fatalf("notAfter = %v, want %v", notAfter, want)
	}
	cert := parseCert(t, certPEM)
	if got := DevIDFromCert(cert); got != "dev-abc123" {
		t.Fatalf("dev_id from cert = %q, want dev-abc123", got)
	}
	if SerialHex(cert) != serial {
		t.Fatalf("serial mismatch: cert=%s issued=%s", SerialHex(cert), serial)
	}
	// Verify chains to the CA and yields the same dev_id + serial.
	gotDev, gotSerial, err := c.Verify(cert, now.Add(24*time.Hour))
	if err != nil {
		t.Fatalf("verify: %v", err)
	}
	if gotDev != "dev-abc123" || gotSerial != serial {
		t.Fatalf("verify = (%q,%q), want (dev-abc123,%s)", gotDev, gotSerial, serial)
	}
}

func TestVerifyRejectsExpiredAndForeign(t *testing.T) {
	c, _ := NewFromSeed(seed())
	now := time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)
	certPEM, _, _, _ := c.Issue(devKey(t), "dev-x", 30, now)
	cert := parseCert(t, certPEM)

	// Expired: 40 days later, past the 30d NotAfter.
	if _, _, err := c.Verify(cert, now.Add(40*24*time.Hour)); err == nil {
		t.Fatal("expired cert verified; want error")
	}

	// Foreign CA: a cert issued by a DIFFERENT CA must not verify against c.
	other, _ := New()
	foreignPEM, _, _, _ := other.Issue(devKey(t), "dev-y", 30, now)
	foreign := parseCert(t, foreignPEM)
	if _, _, err := c.Verify(foreign, now); err == nil {
		t.Fatal("foreign cert verified against wrong CA; want error")
	}
}

func TestIssueRejectsNonEd25519(t *testing.T) {
	c, _ := NewFromSeed(seed())
	// An RSA/ECDSA key is not the device model — Issue must refuse it.
	if _, _, _, err := c.Issue("not-a-key", "dev-x", 30, time.Now()); err == nil {
		t.Fatal("Issue accepted a non-ed25519 key; want error")
	}
}

func TestSerialsAreUnique(t *testing.T) {
	c, _ := NewFromSeed(seed())
	now := time.Now()
	seen := map[string]bool{}
	for i := 0; i < 100; i++ {
		_, serial, _, err := c.Issue(devKey(t), "dev-x", 30, now)
		if err != nil {
			t.Fatal(err)
		}
		if seen[serial] {
			t.Fatalf("duplicate serial %s", serial)
		}
		seen[serial] = true
	}
}

func TestSPKISHA256Stable(t *testing.T) {
	c, _ := NewFromSeed(seed())
	certPEM, _, _, _ := c.Issue(devKey(t), "dev-x", 30, time.Now())
	cert := parseCert(t, certPEM)
	a := SPKISHA256(cert)
	b := SPKISHA256(cert)
	if a == "" || a != b {
		t.Fatalf("SPKI pin not stable: %q vs %q", a, b)
	}
}

func parseCert(t *testing.T, certPEM []byte) *x509.Certificate {
	t.Helper()
	block, _ := pem.Decode(certPEM)
	if block == nil {
		t.Fatal("not PEM")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}
