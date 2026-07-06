package sign

import (
	"crypto/ed25519"
	"errors"
	"time"

	"tokenomics/internal/wire"
)

// CodeReleaseInvalid is the compliance code the agent emits when a release fails
// VerifyRelease — an unsigned release, a release signed only by the online
// sub-key (not the air-gapped root), an untrusted/expired root key, or a
// sha256 mismatch between the pointer and the downloaded artifact. The agent
// refuses to apply/execute such a release (ADR-S29, §8).
const CodeReleaseInvalid = "release_sig_invalid"

// ErrReleaseUnverified wraps every VerifyRelease rejection so callers can branch
// on a single sentinel while still reading the specific *VerifyError reason.
var ErrReleaseUnverified = errors.New("sign: release failed root-signed verification")

// releaseSigningBytes is the canonical byte string a ROOT key signs for a release
// pointer: version|sha256|ring. It MUST stay byte-identical to
// store.ReleaseSigMessage (the server-side signer) so a signature produced there
// verifies here. Kept local so this package stays a stdlib+wire leaf.
func releaseSigningBytes(rel wire.ReleasePtr) []byte {
	return []byte(rel.Version + "|" + rel.SHA256 + "|" + rel.Ring)
}

// VerifyRelease is the agent's release gate (ADR-S29, §8, VAL-SIGN-001). A
// release is accepted ONLY when:
//
//  1. Its declared SHA256 matches artifactSHA — the sha256 the agent computed over
//     the actual downloaded bytes (a sha256-mismatch release is rejected). When
//     artifactSHA is empty the caller is verifying the pointer alone and this
//     check is skipped.
//  2. Its signature verifies against a pinned ROOT key (role "root", unexpired) in
//     the trust store — chaining to the AIR-GAPPED root, NOT the online sub-key. A
//     release signed only by the online sub-key (or unsigned) therefore fails: the
//     sub-key's public key is role "subkey", never tried as a root anchor, so a
//     compromised server holding only the sub-key cannot forge fleet code.
//
// Every rejection is a *VerifyError{Code: CodeReleaseInvalid} wrapping
// ErrReleaseUnverified. now gates root-key expiry.
func VerifyRelease(rel wire.ReleasePtr, artifactSHA string, ts TrustStore, now time.Time) error {
	if artifactSHA != "" && rel.SHA256 != artifactSHA {
		return releaseInvalid("release sha256 does not match the downloaded artifact")
	}
	if len(rel.Sig) == 0 {
		return releaseInvalid("release is unsigned (no ROOT signature)")
	}
	msg := releaseSigningBytes(rel)
	// Try EVERY pinned ROOT key; a match against any unexpired root accepts. A
	// sub-key signature never matches a root pubkey, so a sub-key-only release is
	// rejected here.
	triedRoot := false
	for _, k := range ts.Keys {
		if k.Role != RoleRoot {
			continue
		}
		triedRoot = true
		if !k.NotAfter.IsZero() && now.After(k.NotAfter) {
			continue // expired root anchor
		}
		if ed25519.Verify(ed25519.PublicKey(k.Pub), msg, rel.Sig) {
			return nil
		}
	}
	if !triedRoot {
		return releaseInvalid("no pinned ROOT key available to verify the release")
	}
	return releaseInvalid("release signature does not chain to a pinned ROOT key (sub-key-only or forged)")
}

func releaseInvalid(reason string) *VerifyError {
	return &VerifyError{Code: CodeReleaseInvalid, Reason: reason, Err: ErrReleaseUnverified}
}
