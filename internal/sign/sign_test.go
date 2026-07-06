package sign_test

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	"tokenomics/internal/sign"
	"tokenomics/internal/wire"
)

// newKey derives a deterministic ed25519 keypair from a seed byte.
func newKey(seed byte) (ed25519.PublicKey, ed25519.PrivateKey) {
	s := make([]byte, ed25519.SeedSize)
	for i := range s {
		s[i] = seed + byte(i)
	}
	priv := ed25519.NewKeyFromSeed(s)
	return priv.Public().(ed25519.PublicKey), priv
}

func sampleDesired(version uint64) wire.DesiredState {
	return wire.DesiredState{
		SchemaVersion: "ds1",
		ConfigID:      "cfg-baseline",
		Rev:           "abc123",
		Version:       version,
		Policy: wire.Policy{Version: 2, Organization: "acme", Tools: []wire.ToolPolicy{
			{ID: "plan-arbitrage", Desired: boolp(true)},
		}},
		Sensitivity: wire.SensitivityPolicy{DefaultSensitive: true, NonSensitiveRepos: []string{"github.com/acme/*"}, RequiredAuthForSensitive: []string{"api"}},
		Window:      wire.DeployWindow{Days: []int{1, 2, 3, 4, 5}, Start: "22:00", End: "06:00", TZ: "device-local"},
	}
}

func boolp(b bool) *bool { return &b }

// VAL-DESIRED-006: the online sub-key signer stamps SignedBy + a verifying Sig.
func TestSubKeySigner_SignsAndVerifies(t *testing.T) {
	pub, priv := newKey(0x11)
	s, err := sign.NewSubKeySigner("subkey-1", priv)
	if err != nil {
		t.Fatalf("new signer: %v", err)
	}
	if !s.Configured() || s.KeyID() != "subkey-1" {
		t.Fatalf("signer state: configured=%v keyid=%q", s.Configured(), s.KeyID())
	}
	d := sampleDesired(10)
	if err := s.SignDesired(&d); err != nil {
		t.Fatalf("sign: %v", err)
	}
	if d.SignedBy != "subkey-1" {
		t.Fatalf("SignedBy=%q, want subkey-1", d.SignedBy)
	}
	if err := d.Verify(pub); err != nil {
		t.Fatalf("verify against sub-key pub: %v", err)
	}
}

// VAL-DESIRED-007: with no signing identity the guard REFUSES — it returns an
// explicit error and never fabricates a Sig an agent would accept.
func TestNoopSigner_RefusesToSign(t *testing.T) {
	var n sign.NoopSigner
	d := sampleDesired(10)
	err := n.SignDesired(&d)
	if !errors.Is(err, sign.ErrNoSigningIdentity) {
		t.Fatalf("NoopSigner.SignDesired err=%v, want ErrNoSigningIdentity", err)
	}
	if len(d.Sig) != 0 || d.SignedBy != "" {
		t.Fatalf("NoopSigner fabricated signature: SignedBy=%q Sig=%x", d.SignedBy, d.Sig)
	}
	if n.Configured() || n.KeyID() != "" {
		t.Fatalf("NoopSigner reports configured/keyid: %v %q", n.Configured(), n.KeyID())
	}
	// An agent with a real trust-list must reject the unconfigured server's output.
	pub, _ := newKey(0x22)
	ts := sign.TrustStore{Keys: []wire.KeyRef{{ID: "subkey-1", Pub: pub, Role: sign.RoleSubkey}}}
	if _, verr := sign.VerifyBeforeCache(d, ts, time.Now()); verr == nil {
		t.Fatal("agent accepted an unsigned unit from an unconfigured server")
	}
}

func TestNewSubKeySigner_BadInput(t *testing.T) {
	_, priv := newKey(0x33)
	if _, err := sign.NewSubKeySigner("", priv); err == nil {
		t.Fatal("empty key-id accepted")
	}
	if _, err := sign.NewSubKeySigner("k", ed25519.PrivateKey("short")); err == nil {
		t.Fatal("short private key accepted")
	}
}
