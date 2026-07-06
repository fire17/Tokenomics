package sign

import (
	"crypto/ed25519"
	"errors"

	"tokenomics/internal/wire"
)

// ErrNoSigningIdentity is returned by the no-op Signer when the server has no
// signing identity provisioned (the D-4 deferred sign-off, SIGN=1 guard). It is
// the honest fail-closed signal: the server refuses to emit a bogus signature an
// agent would then reject (VAL-DESIRED-007).
var ErrNoSigningIdentity = errors.New("sign: no signing identity configured (SIGN=1 no-op guard)")

// Signer stamps a DesiredState with an online sub-key signature. It is the
// server-side half of the seam; the agent never holds a Signer. Implementations
// set SignedBy to the signing key-id and Sig to the ed25519 signature.
type Signer interface {
	// SignDesired sets d.SignedBy to the signing key-id and d.Sig to the ed25519
	// signature over the canonical unit. It returns an error (never a bogus
	// signature) when no identity is configured.
	SignDesired(d *wire.DesiredState) error
	// KeyID is the sub-key id this signer stamps into SignedBy (empty when
	// unconfigured).
	KeyID() string
	// Configured reports whether a real signing identity is present.
	Configured() bool
}

// SubKeySigner is the real online sub-key signer (ADR-S29). It holds the
// short-lived sub-key PRIVATE key and stamps each per-dev DesiredState. A 500-dev
// fan-out calls SignDesired once per dev — an ed25519 sign is well under the
// <3ms/dev budget (VAL-DESIRED-006).
type SubKeySigner struct {
	keyID string
	priv  ed25519.PrivateKey
}

// NewSubKeySigner builds a SubKeySigner from a key-id and its ed25519 private
// key. An empty key-id or a wrong-length key is an error, never a silent misuse.
func NewSubKeySigner(keyID string, priv ed25519.PrivateKey) (*SubKeySigner, error) {
	if keyID == "" {
		return nil, errors.New("sign: sub-key id required")
	}
	if len(priv) != ed25519.PrivateKeySize {
		return nil, errors.New("sign: invalid sub-key private key length")
	}
	return &SubKeySigner{keyID: keyID, priv: priv}, nil
}

// SignDesired stamps SignedBy + Sig. The signature covers every field except Sig
// (wire.DesiredState.SigningBytes), so any later mutation invalidates it.
func (s *SubKeySigner) SignDesired(d *wire.DesiredState) error {
	if d == nil {
		return errors.New("sign: nil desired state")
	}
	d.SignedBy = s.keyID
	return d.Sign(s.priv)
}

// KeyID returns the sub-key id.
func (s *SubKeySigner) KeyID() string { return s.keyID }

// Configured reports true — a SubKeySigner always holds a real identity.
func (s *SubKeySigner) Configured() bool { return true }

// NoopSigner is the honest no-op guard for the deferred sign-off (D-4, SIGN=1).
// With no signing identity provisioned it refuses to fabricate a signature and
// fails loud/closed — SignDesired returns ErrNoSigningIdentity rather than
// emitting a zero/garbage Sig that an agent's real trust-list would (correctly)
// reject anyway. The deferred machinery is a named seam, not silently-broken
// signing (VAL-DESIRED-007).
type NoopSigner struct{}

// SignDesired refuses: it returns ErrNoSigningIdentity and leaves d unsigned.
func (NoopSigner) SignDesired(d *wire.DesiredState) error {
	// Deliberately do NOT touch d.SignedBy or d.Sig — an unconfigured server
	// emits nothing an agent could mistake for a valid signature.
	return ErrNoSigningIdentity
}

// KeyID returns "" — no configured identity.
func (NoopSigner) KeyID() string { return "" }

// Configured reports false.
func (NoopSigner) Configured() bool { return false }

var (
	_ Signer = (*SubKeySigner)(nil)
	_ Signer = NoopSigner{}
)
