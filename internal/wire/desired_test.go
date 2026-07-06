package wire

import (
	"bufio"
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// readShapeGolden reads a "<field> <...>" golden, skipping comment/blank lines.
func readShapeGolden(t *testing.T, name string) []string {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var lines []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		lines = append(lines, line)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return lines
}

// TestDesiredStateShape (VAL-WIRE-002): reflect-enumerate wire.DesiredState's
// fields (name + reflect.Kind) and assert byte-equality to the checked-in golden
// transcribed from RECONCILIATION RES-7. A renamed/missing/extra/reordered field
// fails.
func TestDesiredStateShape(t *testing.T) {
	want := readShapeGolden(t, "desired_state_shape.golden")
	rt := reflect.TypeOf(DesiredState{})
	if rt.NumField() != len(want) {
		t.Fatalf("field count: got %d, want %d (golden has %d entries)", rt.NumField(), len(want), len(want))
	}
	for i := 0; i < rt.NumField(); i++ {
		f := rt.Field(i)
		got := f.Name + " " + f.Type.Kind().String()
		if got != want[i] {
			t.Errorf("field %d: got %q, want %q", i, got, want[i])
		}
	}
}

// TestDesiredStateSignRoundTrip (VAL-WIRE-002 companion): sign a fixture, verify,
// then mutate ONE byte of every non-Sig field family and assert verification
// fails — Sig covers canonical-JSON of all fields except Sig (RES-7).
func TestDesiredStateSignRoundTrip(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	base := goldenFixtures()["DesiredState"].(DesiredState)
	base.Sig = nil

	signed := base
	if err := signed.Sign(priv); err != nil {
		t.Fatal(err)
	}
	if len(signed.Sig) == 0 {
		t.Fatal("Sign left Sig empty")
	}
	if err := signed.Verify(pub); err != nil {
		t.Fatalf("Verify on freshly signed state: %v", err)
	}

	// An unsigned state reports ErrUnsigned.
	if err := base.Verify(pub); !errors.Is(err, ErrUnsigned) {
		t.Errorf("Verify(unsigned): got %v, want ErrUnsigned", err)
	}

	// Mutating any non-Sig field must break verification.
	mutators := map[string]func(*DesiredState){
		"SchemaVersion": func(d *DesiredState) { d.SchemaVersion += "x" },
		"ConfigID":      func(d *DesiredState) { d.ConfigID += "x" },
		"Rev":           func(d *DesiredState) { d.Rev += "x" },
		"Version":       func(d *DesiredState) { d.Version++ },
		"Policy":        func(d *DesiredState) { d.Policy.Organization += "x" },
		"Sensitivity":   func(d *DesiredState) { d.Sensitivity.DefaultSensitive = !d.Sensitivity.DefaultSensitive },
		"Release":       func(d *DesiredState) { d.Release = &ReleasePtr{Version: "9.9.9"} },
		"Waves":         func(d *DesiredState) { d.Waves = append(append([]Wave{}, d.Waves...), Wave{Pct: 1}) },
		"Window":        func(d *DesiredState) { d.Window.TZ += "x" },
		"Freeze":        func(d *DesiredState) { d.Freeze = nil },
		"Trust":         func(d *DesiredState) { d.Trust = nil },
		"SignedBy":      func(d *DesiredState) { d.SignedBy += "x" },
	}
	for field, mut := range mutators {
		tampered := signed // struct copy; slices/pointers replaced by mutators, not aliased-mutated
		mut(&tampered)
		if err := tampered.Verify(pub); !errors.Is(err, ErrBadSignature) {
			t.Errorf("Verify after mutating %s: got %v, want ErrBadSignature", field, err)
		}
	}

	// A different key does not verify.
	otherPub, _, _ := ed25519.GenerateKey(nil)
	if err := signed.Verify(otherPub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("Verify(wrong key): got %v, want ErrBadSignature", err)
	}
}

// TestVerify_BadKeyLength_NoPanic: a non-32-byte public key must yield a clean
// ErrBadSignature, never a panic — Go's ed25519.Verify panics on a mis-sized key,
// so Verify guards the length first (VAL-WIRE-004 never-panic on malformed input;
// RES-7 clean rejection). The test running to completion is itself the no-panic
// assertion. (gap-hunt finding: internal/wire/desired.go Verify was unguarded.)
func TestVerify_BadKeyLength_NoPanic(t *testing.T) {
	_, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	d := goldenFixtures()["DesiredState"].(DesiredState)
	d.Sig = nil
	if err := d.Sign(priv); err != nil {
		t.Fatal(err)
	}
	tb := goldenFixtures()["TrustBundle"].(TrustBundle)
	tb.Sig = nil
	if err := tb.Sign(priv); err != nil {
		t.Fatal(err)
	}
	// Sig is present (signed), so Verify passes the ErrUnsigned guard and reaches the
	// key-length guard; every wrong size must be a clean ErrBadSignature, no panic.
	for _, n := range []int{0, 1, 16, 31, 33, 64} {
		key := make([]byte, n)
		if err := d.Verify(key); !errors.Is(err, ErrBadSignature) {
			t.Errorf("DesiredState.Verify(%d-byte key): got %v, want ErrBadSignature", n, err)
		}
		if err := tb.Verify(key); !errors.Is(err, ErrBadSignature) {
			t.Errorf("TrustBundle.Verify(%d-byte key): got %v, want ErrBadSignature", n, err)
		}
	}
}

// TestTrustBundleSignRoundTrip: TrustBundle Sig covers (Keys, RootKeyID); mutating
// either breaks verification (ADR-S24).
func TestTrustBundleSignRoundTrip(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	tb := goldenFixtures()["TrustBundle"].(TrustBundle)
	tb.Sig = nil
	if err := tb.Sign(priv); err != nil {
		t.Fatal(err)
	}
	if err := tb.Verify(pub); err != nil {
		t.Fatalf("Verify freshly signed: %v", err)
	}

	badKeys := tb
	badKeys.Keys = append(append([]KeyRef{}, tb.Keys...), KeyRef{ID: "rogue", Role: "subkey"})
	if err := badKeys.Verify(pub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("Verify after adding key: got %v, want ErrBadSignature", err)
	}

	badRoot := tb
	badRoot.RootKeyID += "x"
	if err := badRoot.Verify(pub); !errors.Is(err, ErrBadSignature) {
		t.Errorf("Verify after mutating RootKeyID: got %v, want ErrBadSignature", err)
	}
}

// TestSigningBytesExcludesSig proves SigningBytes omits the TOP-LEVEL Sig, so
// signing is over "all fields except Sig". Nested sub-object signatures
// (Release.Sig, Freeze.Sig, Trust.Sig) are legitimately part of the signed
// payload and must remain.
func TestSigningBytesExcludesSig(t *testing.T) {
	d := goldenFixtures()["DesiredState"].(DesiredState)
	marker := []byte("TOP-LEVEL-SIG-MARKER-UNIQUE")
	encMarker := base64.StdEncoding.EncodeToString(marker) // json marshals []byte as base64
	d.Sig = marker

	b, err := d.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(b, []byte(encMarker)) {
		t.Errorf("SigningBytes contains the top-level Sig value:\n%s", b)
	}
	// The full marshal DOES carry the top-level sig — proving the fixture set it.
	full, _ := json.Marshal(d)
	if !bytes.Contains(full, []byte(encMarker)) {
		t.Error("sanity: full marshal should include the top-level sig")
	}
	// Nested sub-object sigs remain part of the signed payload.
	if !bytes.Contains(b, []byte(base64.StdEncoding.EncodeToString([]byte("release-sig")))) {
		t.Error("SigningBytes should retain the nested Release.Sig")
	}
	// Changing ONLY the top-level Sig must not change SigningBytes.
	d2 := d
	d2.Sig = []byte("totally-different")
	b2, _ := d2.SigningBytes()
	if !bytes.Equal(b, b2) {
		t.Error("SigningBytes changed when only the top-level Sig changed")
	}
}
