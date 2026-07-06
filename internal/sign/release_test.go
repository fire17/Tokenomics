package sign_test

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	"tokenomics/internal/sign"
	"tokenomics/internal/wire"
)

// releaseSig signs version|sha256|ring with priv (matches store.ReleaseSigMessage
// and sign's internal releaseSigningBytes).
func releaseSig(priv ed25519.PrivateKey, version, sha, ring string) []byte {
	return ed25519.Sign(priv, []byte(version+"|"+sha+"|"+ring))
}

// VAL-SIGN-001: VerifyRelease requires a ROOT-signed release. A ROOT-signed
// release is accepted; a sub-key-only release is rejected; a sha256-mismatch
// release is rejected — release code-exec stays behind the offline root even when
// the online sub-key is available.
func TestVerifyRelease_RootRequired(t *testing.T) {
	rootPub, rootPriv := newKey(0x01)
	subPub, subPriv := newKey(0x02)
	ts := sign.TrustStore{
		Keys: []wire.KeyRef{
			{ID: "root-1", Pub: rootPub, NotAfter: testNow.AddDate(10, 0, 0), Role: sign.RoleRoot},
			{ID: "subkey-1", Pub: subPub, NotAfter: testNow.AddDate(0, 0, 30), Role: sign.RoleSubkey},
		},
	}
	const version, sha, ring = "1.5.0", "deadbeefsha", "stable"

	// (a) ROOT-signed → accepted.
	rootRel := wire.ReleasePtr{Version: version, SHA256: sha, Ring: ring, Sig: releaseSig(rootPriv, version, sha, ring)}
	if err := sign.VerifyRelease(rootRel, sha, ts, testNow); err != nil {
		t.Fatalf("ROOT-signed release rejected: %v", err)
	}

	// (b) sub-key-signed only → rejected (the online sub-key cannot forge fleet code).
	subRel := wire.ReleasePtr{Version: version, SHA256: sha, Ring: ring, Sig: releaseSig(subPriv, version, sha, ring)}
	if err := sign.VerifyRelease(subRel, sha, ts, testNow); err == nil {
		t.Fatal("a sub-key-signed release was accepted — root anchor bypassed")
	} else {
		assertReleaseInvalid(t, err)
	}

	// (c) sha256 mismatch (root-signed the WRONG hash, artifact differs) → rejected.
	if err := sign.VerifyRelease(rootRel, "a-different-artifact-sha", ts, testNow); err == nil {
		t.Fatal("a sha256-mismatched release was accepted")
	} else {
		assertReleaseInvalid(t, err)
	}

	// (d) unsigned → rejected.
	unsigned := wire.ReleasePtr{Version: version, SHA256: sha, Ring: ring}
	if err := sign.VerifyRelease(unsigned, sha, ts, testNow); err == nil {
		t.Fatal("an unsigned release was accepted")
	}
}

// A root key past its expiry cannot verify a release.
func TestVerifyRelease_ExpiredRootRejected(t *testing.T) {
	rootPub, rootPriv := newKey(0x01)
	ts := sign.TrustStore{Keys: []wire.KeyRef{
		{ID: "root-1", Pub: rootPub, NotAfter: testNow.Add(-time.Hour), Role: sign.RoleRoot},
	}}
	rel := wire.ReleasePtr{Version: "1.5.0", SHA256: "s", Ring: "stable", Sig: releaseSig(rootPriv, "1.5.0", "s", "stable")}
	if err := sign.VerifyRelease(rel, "s", ts, testNow); err == nil {
		t.Fatal("an expired root anchor verified a release")
	}
}

func assertReleaseInvalid(t *testing.T, err error) {
	t.Helper()
	if !errors.Is(err, sign.ErrReleaseUnverified) {
		t.Fatalf("err %v does not wrap ErrReleaseUnverified", err)
	}
	var ve *sign.VerifyError
	if !errors.As(err, &ve) || ve.Code != sign.CodeReleaseInvalid {
		t.Fatalf("err %v is not a release-invalid VerifyError", err)
	}
}

// VAL-SIGN-002: when a root-signed TrustBundle DROPS a sub-key's key-id, a
// subsequent DesiredState SignedBy that dropped key-id is rejected as
// policy_sig_invalid (leaked-sub-key revocation), while a state signed by the
// still-listed key is accepted.
func TestVerify_DroppedSubKeyRevoked(t *testing.T) {
	rootPub, rootPriv := newKey(0x01)
	k1Pub, k1Priv := newKey(0x02) // to be revoked
	k2Pub, k2Priv := newKey(0x03) // stays listed

	// Agent pins root + BOTH sub-keys initially.
	ts := sign.TrustStore{
		Keys: []wire.KeyRef{
			{ID: "root-1", Pub: rootPub, NotAfter: testNow.AddDate(10, 0, 0), Role: sign.RoleRoot},
			{ID: "k1", Pub: k1Pub, NotAfter: testNow.AddDate(0, 0, 30), Role: sign.RoleSubkey},
			{ID: "k2", Pub: k2Pub, NotAfter: testNow.AddDate(0, 0, 30), Role: sign.RoleSubkey},
		},
		VersionFloor: 5,
	}

	// A root-signed trust-list that DROPS k1 (lists only root + k2).
	drop := wire.TrustBundle{
		RootKeyID: "root-1",
		Keys: []wire.KeyRef{
			{ID: "root-1", Pub: rootPub, NotAfter: testNow.AddDate(10, 0, 0), Role: sign.RoleRoot},
			{ID: "k2", Pub: k2Pub, NotAfter: testNow.AddDate(0, 0, 30), Role: sign.RoleSubkey},
		},
	}
	if err := drop.Sign(rootPriv); err != nil {
		t.Fatalf("sign drop bundle: %v", err)
	}

	// Sync 1: deliver the drop bundle on a k2-signed unit → accepted, k1 revoked.
	d1 := sampleDesired(10)
	d1.Trust = &drop
	d1 = signWith(d1, "k2", k2Priv)
	merged, err := sign.VerifyBeforeCache(d1, ts, testNow)
	if err != nil {
		t.Fatalf("drop-bundle unit (k2-signed) rejected: %v", err)
	}
	// The persisted trust list must no longer contain k1.
	for _, k := range merged {
		if k.ID == "k1" {
			t.Fatal("k1 still present after a root-signed drop bundle")
		}
	}

	// Persist the rotated trust (as the agent does) for the next sync.
	tsAfter := sign.TrustStore{Keys: merged, VersionFloor: 5, LastVersion: 10}

	// Sync 2: a unit VALIDLY SignedBy the now-revoked k1 → rejected policy_sig_invalid.
	d2 := sampleDesired(11)
	d2 = signWith(d2, "k1", k1Priv) // genuinely signed by k1, but k1 is revoked
	if _, err := sign.VerifyBeforeCache(d2, tsAfter, testNow); err == nil {
		t.Fatal("a unit signed by the REVOKED k1 was accepted")
	} else {
		assertSigInvalid(t, err)
	}

	// Sync 3: a unit signed by the still-listed k2 → accepted.
	d3 := sampleDesired(12)
	d3 = signWith(d3, "k2", k2Priv)
	if _, err := sign.VerifyBeforeCache(d3, tsAfter, testNow); err != nil {
		t.Fatalf("a unit signed by the still-listed k2 was rejected: %v", err)
	}
}
