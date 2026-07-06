package sign

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"time"

	"tokenomics/internal/wire"
)

// CodeSigInvalid is the compliance code an agent emits when a DesiredState fails
// the verify-before-cache gate — a forged/tampered signature, an untrusted or
// expired signing key, a rogue (non-root-signed) trust bundle, or a
// downgraded/replayed Version below the floor. It is the single machine code the
// contract asserts (RES-7 / ADR-7); the agent keeps its last-good cache and does
// NOT apply.
const CodeSigInvalid = "policy_sig_invalid"

// Roles a KeyRef may carry in a trust list.
const (
	RoleRoot   = "root"
	RoleSubkey = "subkey"
)

// TrustStore is the agent's pinned trust anchor plus its anti-replay state. Keys
// holds the pinned ROOT key(s) (role "root", pinned out-of-band at enroll) and
// any sub-keys learned so far (role "subkey"). VersionFloor is the
// server-current floor handed out at enroll/renew and persisted 0600 (§10);
// LastVersion is the Version of the last-good cached desired. The effective
// minimum a fresh unit must meet is max(VersionFloor, LastVersion).
type TrustStore struct {
	Keys         []wire.KeyRef
	VersionFloor uint64
	LastVersion  uint64
}

// VerifyError carries the stable compliance Code plus a human Reason. It wraps
// any underlying wire error for errors.Is/As.
type VerifyError struct {
	Code   string
	Reason string
	Err    error
}

func (e *VerifyError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("%s: %s: %v", e.Code, e.Reason, e.Err)
	}
	return fmt.Sprintf("%s: %s", e.Code, e.Reason)
}

func (e *VerifyError) Unwrap() error { return e.Err }

func sigInvalid(reason string, err error) *VerifyError {
	return &VerifyError{Code: CodeSigInvalid, Reason: reason, Err: err}
}

// VerifyBeforeCache runs the RES-7 verify-before-cache ORDER on d and returns the
// (possibly rotation-merged) trust key-set the caller should persist on success.
// The order is load-bearing — a compromised server (holding no root key) must not
// be able to inject a rogue sub-key, and a validly-signed-but-older unit must not
// downgrade the agent:
//
//  1. Trust FIRST. If d.Trust != nil, verify that bundle against a PINNED root
//     key (matched by RootKeyID, role "root") and merge its keys into the working
//     trust list. A Trust bundle NOT signed by a pinned root ⇒ reject the whole
//     unit (nothing merged, nothing cached).
//  2. Sub-key signature. Look up d.SignedBy in the MERGED trust list; it must be a
//     known, unexpired key; verify d.Sig against its pubkey (over every field but
//     Sig). A missing/expired key or a bad signature ⇒ reject.
//  3. Monotonic Version. d.Version must be ≥ max(VersionFloor, LastVersion). A
//     lower Version — even one that is validly signed, even after a cache wipe
//     that reset LastVersion to 0 (the floor still bites) — is a
//     downgrade/replay ⇒ reject.
//
// Every rejection is a *VerifyError with Code == CodeSigInvalid. On success the
// caller may cache the unit and persist the returned key-set (so an in-band
// rotation survives a restart) and advance its stored Version.
func VerifyBeforeCache(d wire.DesiredState, ts TrustStore, now time.Time) ([]wire.KeyRef, error) {
	trust := make([]wire.KeyRef, len(ts.Keys))
	copy(trust, ts.Keys)

	// ---- 1. Process an embedded root-signed TrustBundle FIRST --------------
	if d.Trust != nil {
		root, ok := findKey(trust, d.Trust.RootKeyID)
		if !ok || root.Role != RoleRoot {
			return nil, sigInvalid("trust bundle names a root key that is not pinned", nil)
		}
		if err := d.Trust.Verify(ed25519.PublicKey(root.Pub)); err != nil {
			return nil, sigInvalid("trust bundle signature does not chain to the pinned root", err)
		}
		// A root-signed bundle is AUTHORITATIVE for the sub-key set: the resulting
		// trust list is exactly the bundle's keys, plus any locally-pinned ROOT keys
		// the bundle omits (roots are pinned out-of-band; a bundle rotates sub-keys,
		// it does not drop the anchor). A sub-key the bundle no longer lists is thus
		// DROPPED — this is how a leaked online sub-key is revoked (ADR-S24/ADR-S29):
		// a later unit still validly SignedBy that dropped key-id fails at step 2
		// because the key is no longer in the trust list (VAL-SIGN-002).
		trust = authoritativeTrust(trust, d.Trust.Keys)
	}

	// ---- 2. Verify the sub-key signature against the MERGED trust list -----
	signer, ok := findKey(trust, d.SignedBy)
	if !ok {
		return nil, sigInvalid("signed_by names a key that is not in the trust list", nil)
	}
	if !signer.NotAfter.IsZero() && now.After(signer.NotAfter) {
		return nil, sigInvalid("signing key has expired", nil)
	}
	if err := d.Verify(ed25519.PublicKey(signer.Pub)); err != nil {
		return nil, sigInvalid("desired-state signature verification failed", err)
	}

	// ---- 3. Enforce the monotonic Version / anti-replay floor --------------
	floor := ts.VersionFloor
	if ts.LastVersion > floor {
		floor = ts.LastVersion
	}
	if d.Version < floor {
		return nil, sigInvalid(fmt.Sprintf("version %d is below the anti-replay floor %d (downgrade/replay)", d.Version, floor), errReplay)
	}

	return trust, nil
}

// errReplay is a sentinel so callers can distinguish a downgrade/replay rejection
// from a cryptographic failure while still branching on the same compliance code.
var errReplay = errors.New("sign: version below anti-replay floor")

// IsReplay reports whether err is (or wraps) the anti-replay-floor rejection.
func IsReplay(err error) bool { return errors.Is(err, errReplay) }

// findKey returns the first key with the given id.
func findKey(keys []wire.KeyRef, id string) (wire.KeyRef, bool) {
	for _, k := range keys {
		if k.ID == id {
			return k, true
		}
	}
	return wire.KeyRef{}, false
}

// authoritativeTrust returns the trust list a root-signed bundle establishes: the
// bundle's keys are AUTHORITATIVE, plus any locally-pinned ROOT keys the bundle
// omits (a bundle rotates sub-keys but never drops the out-of-band root anchor).
//
// The consequence is revocation-by-omission: a sub-key present in the old pinned
// set but ABSENT from the new bundle is DROPPED, so a later DesiredState still
// validly SignedBy that dropped key-id is rejected (the leaked-sub-key revocation
// path, VAL-SIGN-002). Order is deterministic: bundle keys first (in bundle
// order), then the retained pinned roots (in pinned order), so the persisted trust
// list is stable across restarts.
func authoritativeTrust(pinned, bundle []wire.KeyRef) []wire.KeyRef {
	out := make([]wire.KeyRef, len(bundle))
	copy(out, bundle)
	inBundle := make(map[string]bool, len(bundle))
	for _, k := range bundle {
		inBundle[k.ID] = true
	}
	// Retain pinned ROOT anchors the bundle omits (roots are pinned out-of-band;
	// a sub-key rotation bundle need not re-list them, and must not drop them).
	for _, k := range pinned {
		if k.Role == RoleRoot && !inBundle[k.ID] {
			out = append(out, k)
		}
	}
	return out
}
