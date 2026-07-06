package sign_test

import (
	"crypto/ed25519"
	"errors"
	"testing"
	"time"

	"tokenomics/internal/sign"
	"tokenomics/internal/wire"
)

var testNow = time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)

// signWith stamps SignedBy=keyID and Sig over d with priv.
func signWith(d wire.DesiredState, keyID string, priv ed25519.PrivateKey) wire.DesiredState {
	d.SignedBy = keyID
	if err := d.Sign(priv); err != nil {
		panic(err)
	}
	return d
}

// baseTrust pins a root + the current sub-key, floor N.
func baseTrust(rootPub, subPub ed25519.PublicKey, floor uint64) sign.TrustStore {
	return sign.TrustStore{
		Keys: []wire.KeyRef{
			{ID: "root-1", Pub: rootPub, NotAfter: testNow.AddDate(10, 0, 0), Role: sign.RoleRoot},
			{ID: "subkey-1", Pub: subPub, NotAfter: testNow.AddDate(0, 0, 30), Role: sign.RoleSubkey},
		},
		VersionFloor: floor,
	}
}

// VAL-DESIRED-002 (positive): a valid, monotonic unit verifies and caches.
func TestVerify_HappyPath(t *testing.T) {
	rootPub, _ := newKey(0x01)
	subPub, subPriv := newKey(0x02)
	ts := baseTrust(rootPub, subPub, 5)
	ts.LastVersion = 9
	d := signWith(sampleDesired(10), "subkey-1", subPriv)
	if _, err := sign.VerifyBeforeCache(d, ts, testNow); err != nil {
		t.Fatalf("valid unit rejected: %v", err)
	}
}

// VAL-DESIRED-002: a tampered Sig (any field mutated after signing) is rejected.
func TestVerify_TamperedRejected(t *testing.T) {
	rootPub, _ := newKey(0x01)
	subPub, subPriv := newKey(0x02)
	ts := baseTrust(rootPub, subPub, 5)
	d := signWith(sampleDesired(10), "subkey-1", subPriv)
	d.Rev = "tampered" // mutate a signed field
	_, err := sign.VerifyBeforeCache(d, ts, testNow)
	assertSigInvalid(t, err)
}

// VAL-DESIRED-002: a unit signed by a key NOT in the trust list is rejected
// (a compromised server cannot mint a rogue signing key out of thin air).
func TestVerify_UntrustedSignerRejected(t *testing.T) {
	rootPub, _ := newKey(0x01)
	subPub, _ := newKey(0x02)
	_, roguePriv := newKey(0x09)
	ts := baseTrust(rootPub, subPub, 5)
	d := signWith(sampleDesired(10), "rogue-key", roguePriv)
	_, err := sign.VerifyBeforeCache(d, ts, testNow)
	assertSigInvalid(t, err)
}

// VAL-DESIRED-002: a lower Version than cached is a downgrade — rejected.
func TestVerify_DowngradeRejected(t *testing.T) {
	rootPub, _ := newKey(0x01)
	subPub, subPriv := newKey(0x02)
	ts := baseTrust(rootPub, subPub, 5)
	ts.LastVersion = 20
	d := signWith(sampleDesired(19), "subkey-1", subPriv) // validly signed but older
	_, err := sign.VerifyBeforeCache(d, ts, testNow)
	assertSigInvalid(t, err)
	if !sign.IsReplay(err) {
		t.Fatalf("expected replay classification, got %v", err)
	}
}

// VAL-DESIRED-004: the version_floor bites even from a FRESH cache (LastVersion=0).
func TestVerify_VersionFloorFreshCache(t *testing.T) {
	rootPub, _ := newKey(0x01)
	subPub, subPriv := newKey(0x02)
	const N = 42
	ts := baseTrust(rootPub, subPub, N) // floor=N, LastVersion=0 (cache wiped)

	below := signWith(sampleDesired(N-1), "subkey-1", subPriv)
	if _, err := sign.VerifyBeforeCache(below, ts, testNow); err == nil {
		t.Fatal("accepted a validly-signed unit below the version_floor after a cache wipe")
	} else {
		assertSigInvalid(t, err)
		if !sign.IsReplay(err) {
			t.Fatalf("floor rejection should be replay-classified: %v", err)
		}
	}
	atFloor := signWith(sampleDesired(N), "subkey-1", subPriv)
	if _, err := sign.VerifyBeforeCache(atFloor, ts, testNow); err != nil {
		t.Fatalf("rejected a unit AT the floor: %v", err)
	}
}

// VAL-DESIRED-003 (positive): a rotated sub-key delivered ONLY via an embedded
// root-signed TrustBundle is processed FIRST, so the unit it signs verifies even
// though the agent pinned only the root (flag-day-free rotation).
func TestVerify_InBandRotation(t *testing.T) {
	rootPub, rootPriv := newKey(0x01)
	oldSubPub, _ := newKey(0x02)
	newSubPub, newSubPriv := newKey(0x03)

	// Agent pins root + the OLD sub-key only.
	ts := baseTrust(rootPub, oldSubPub, 5)

	// Root-signed bundle carrying the NEW sub-key.
	tb := wire.TrustBundle{
		RootKeyID: "root-1",
		Keys: []wire.KeyRef{
			{ID: "root-1", Pub: rootPub, NotAfter: testNow.AddDate(10, 0, 0), Role: sign.RoleRoot},
			{ID: "subkey-2", Pub: newSubPub, NotAfter: testNow.AddDate(0, 0, 30), Role: sign.RoleSubkey},
		},
	}
	if err := tb.Sign(rootPriv); err != nil {
		t.Fatalf("sign bundle: %v", err)
	}

	d := sampleDesired(10)
	d.Trust = &tb
	d = signWith(d, "subkey-2", newSubPriv) // signed by the freshly-rotated sub-key

	merged, err := sign.VerifyBeforeCache(d, ts, testNow)
	if err != nil {
		t.Fatalf("in-band rotation rejected: %v", err)
	}
	// The merged key-set the agent persists must now include subkey-2.
	found := false
	for _, k := range merged {
		if k.ID == "subkey-2" {
			found = true
		}
	}
	if !found {
		t.Fatal("merged trust list missing the rotated sub-key")
	}
}

// VAL-DESIRED-003 (negative): a TrustBundle NOT signed by the pinned root is a
// rogue sub-key injection — the whole unit is rejected and nothing is merged.
func TestVerify_RogueTrustBundleRejected(t *testing.T) {
	rootPub, _ := newKey(0x01)
	oldSubPub, _ := newKey(0x02)
	_, notRootPriv := newKey(0x08) // NOT the pinned root
	newSubPub, newSubPriv := newKey(0x03)

	ts := baseTrust(rootPub, oldSubPub, 5)
	tb := wire.TrustBundle{
		RootKeyID: "root-1",
		Keys:      []wire.KeyRef{{ID: "subkey-2", Pub: newSubPub, NotAfter: testNow.AddDate(0, 0, 30), Role: sign.RoleSubkey}},
	}
	// Sign the bundle with a NON-root key.
	if err := tb.Sign(notRootPriv); err != nil {
		t.Fatalf("sign bundle: %v", err)
	}
	d := sampleDesired(10)
	d.Trust = &tb
	d = signWith(d, "subkey-2", newSubPriv)
	_, err := sign.VerifyBeforeCache(d, ts, testNow)
	assertSigInvalid(t, err)
}

// An expired signing key is rejected (revocation-by-expiry).
func TestVerify_ExpiredSubKeyRejected(t *testing.T) {
	rootPub, _ := newKey(0x01)
	subPub, subPriv := newKey(0x02)
	ts := sign.TrustStore{
		Keys: []wire.KeyRef{
			{ID: "root-1", Pub: rootPub, Role: sign.RoleRoot},
			{ID: "subkey-1", Pub: subPub, NotAfter: testNow.Add(-time.Hour), Role: sign.RoleSubkey},
		},
		VersionFloor: 5,
	}
	d := signWith(sampleDesired(10), "subkey-1", subPriv)
	_, err := sign.VerifyBeforeCache(d, ts, testNow)
	assertSigInvalid(t, err)
}

// An unsigned unit (empty Sig) is rejected.
func TestVerify_UnsignedRejected(t *testing.T) {
	rootPub, _ := newKey(0x01)
	subPub, _ := newKey(0x02)
	ts := baseTrust(rootPub, subPub, 5)
	d := sampleDesired(10)
	d.SignedBy = "subkey-1"
	_, err := sign.VerifyBeforeCache(d, ts, testNow) // never signed
	assertSigInvalid(t, err)
}

func assertSigInvalid(t *testing.T, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("expected rejection, got nil")
	}
	var ve *sign.VerifyError
	if !errors.As(err, &ve) {
		t.Fatalf("error is not a *sign.VerifyError: %v", err)
	}
	if ve.Code != sign.CodeSigInvalid {
		t.Fatalf("code=%q, want %q", ve.Code, sign.CodeSigInvalid)
	}
}
