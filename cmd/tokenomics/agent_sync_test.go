package main

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/wire"
)

// ---- test rig --------------------------------------------------------------

func syncKey(seed byte) (ed25519.PublicKey, ed25519.PrivateKey) {
	s := make([]byte, ed25519.SeedSize)
	for i := range s {
		s[i] = seed + byte(i)
	}
	priv := ed25519.NewKeyFromSeed(s)
	return priv.Public().(ed25519.PublicKey), priv
}

var farFuture = time.Date(2036, 1, 1, 0, 0, 0, 0, time.UTC)

func syncUnit(version uint64) wire.DesiredState {
	return wire.DesiredState{
		SchemaVersion: "ds1", ConfigID: "cfg-baseline", Rev: "r1", Version: version,
		Policy:      wire.Policy{Version: 2, Organization: "acme", Tools: []wire.ToolPolicy{{ID: "plan-arbitrage", Desired: boolPtr(true)}}},
		Sensitivity: wire.SensitivityPolicy{DefaultSensitive: true, NonSensitiveRepos: []string{"github.com/acme/*"}, RequiredAuthForSensitive: []string{"api"}},
		Window:      wire.DeployWindow{Days: []int{1}, Start: "22:00", End: "06:00", TZ: "device-local"},
	}
}

func mustSign(d wire.DesiredState, keyID string, priv ed25519.PrivateKey) wire.DesiredState {
	d.SignedBy = keyID
	if err := d.Sign(priv); err != nil {
		panic(err)
	}
	return d
}

// desiredHTTP serves a settable DesiredState at GET /v1/desired.
type desiredHTTP struct{ unit wire.DesiredState }

func (h *desiredHTTP) serve() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/desired" {
			http.NotFound(w, r)
			return
		}
		b, _ := json.Marshal(map[string]any{"desired": h.unit, "etag": `"srv"`})
		w.Header().Set("ETag", `"srv"`)
		w.WriteHeader(http.StatusOK)
		w.Write(b)
	}))
}

// writeTrust seeds trust.json with the given keys + floor.
func writeTrust(t *testing.T, dir string, keys []wire.KeyRef, floor uint64) {
	t.Helper()
	b, _ := json.MarshalIndent(trustPins{Keys: keys, VersionFloor: floor}, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, trustPinFile), b, 0o600); err != nil {
		t.Fatalf("write trust: %v", err)
	}
}

// runSync drives `agent sync` and returns (exit, parsed status, desired.json bytes).
func runSync(t *testing.T, server, stateDir string) (int, map[string]any, []byte) {
	t.Helper()
	outF, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer outF.Close()
	errF, _ := os.CreateTemp(t.TempDir(), "err")
	defer errF.Close()

	code := runAgentSync([]string{"--server", server, "--state", stateDir}, outF, errF)

	ob, _ := os.ReadFile(outF.Name())
	var status map[string]any
	_ = json.Unmarshal(ob, &status)
	desiredBytes, _ := os.ReadFile(filepath.Join(stateDir, desiredCacheFile))
	return code, status, desiredBytes
}

func rootAndSub() (rootPub ed25519.PublicKey, rootPriv ed25519.PrivateKey, subPub ed25519.PublicKey, subPriv ed25519.PrivateKey) {
	rootPub, rootPriv = syncKey(0x01)
	subPub, subPriv = syncKey(0x02)
	return
}

func pinnedTrust(rootPub, subPub ed25519.PublicKey, floor uint64) []wire.KeyRef {
	return []wire.KeyRef{
		{ID: "root-1", Pub: rootPub, NotAfter: farFuture, Role: "root"},
		{ID: "subkey-1", Pub: subPub, NotAfter: farFuture, Role: "subkey"},
	}
}

// ---- VAL-DESIRED-002: tampered sig + downgrade both keep the last-good cache --

func TestAgentSync_TamperedSigKeepsCache(t *testing.T) {
	rootPub, _, subPub, subPriv := rootAndSub()
	dir := t.TempDir()
	writeTrust(t, dir, pinnedTrust(rootPub, subPub, 5), 5)

	// First: a good unit v10 is fetched and cached.
	good := mustSign(syncUnit(10), "subkey-1", subPriv)
	srv := (&desiredHTTP{unit: good}).serve()
	if code, st, _ := runSync(t, srv.URL, dir); code != 0 || st["code"] != "ok" {
		t.Fatalf("good sync: code=%d status=%v", code, st)
	}
	srv.Close()
	cachedGood, _ := os.ReadFile(filepath.Join(dir, desiredCacheFile))
	if len(cachedGood) == 0 {
		t.Fatal("good unit was not cached")
	}

	// Now serve a TAMPERED unit (mutated after signing → bad sig).
	tampered := mustSign(syncUnit(11), "subkey-1", subPriv)
	tampered.Rev = "hacked"
	srv2 := (&desiredHTTP{unit: tampered}).serve()
	defer srv2.Close()
	code, st, after := runSync(t, srv2.URL, dir)
	if code == 0 {
		t.Fatal("sync accepted a tampered unit")
	}
	if st["code"] != "policy_sig_invalid" {
		t.Fatalf("expected policy_sig_invalid, got %v", st)
	}
	if string(after) != string(cachedGood) {
		t.Fatal("desired.json changed after a tampered unit (must keep last-good byte-identical)")
	}
	if applied, _ := st["applied"].(bool); applied {
		t.Fatal("tampered unit reported applied=true")
	}
}

func TestAgentSync_DowngradeKeepsCache(t *testing.T) {
	rootPub, _, subPub, subPriv := rootAndSub()
	dir := t.TempDir()
	writeTrust(t, dir, pinnedTrust(rootPub, subPub, 5), 5)

	good := mustSign(syncUnit(10), "subkey-1", subPriv)
	srv := (&desiredHTTP{unit: good}).serve()
	runSync(t, srv.URL, dir)
	srv.Close()
	cachedGood, _ := os.ReadFile(filepath.Join(dir, desiredCacheFile))

	// A validly-signed but LOWER version (downgrade/replay).
	older := mustSign(syncUnit(9), "subkey-1", subPriv)
	srv2 := (&desiredHTTP{unit: older}).serve()
	defer srv2.Close()
	code, st, after := runSync(t, srv2.URL, dir)
	if code == 0 || st["code"] != "policy_sig_invalid" {
		t.Fatalf("downgrade not rejected: code=%d status=%v", code, st)
	}
	if string(after) != string(cachedGood) {
		t.Fatal("desired.json changed after a downgrade")
	}
}

// ---- VAL-DESIRED-004: version_floor bites even from a fresh cache -----------

func TestAgentSync_VersionFloorFreshCache(t *testing.T) {
	rootPub, _, subPub, subPriv := rootAndSub()
	const N = 42

	// Fresh cache (no desired.json), floor=N. Serve N-1 → rejected.
	dir := t.TempDir()
	writeTrust(t, dir, pinnedTrust(rootPub, subPub, N), N)
	below := mustSign(syncUnit(N-1), "subkey-1", subPriv)
	srv := (&desiredHTTP{unit: below}).serve()
	code, st, after := runSync(t, srv.URL, dir)
	srv.Close()
	if code == 0 || st["code"] != "policy_sig_invalid" {
		t.Fatalf("below-floor accepted: code=%d status=%v", code, st)
	}
	if len(after) != 0 {
		t.Fatal("below-floor unit was cached (must not write desired.json)")
	}

	// Serve N → accepted.
	atFloor := mustSign(syncUnit(N), "subkey-1", subPriv)
	srv2 := (&desiredHTTP{unit: atFloor}).serve()
	defer srv2.Close()
	code2, st2, after2 := runSync(t, srv2.URL, dir)
	if code2 != 0 || st2["code"] != "ok" {
		t.Fatalf("at-floor rejected: code=%d status=%v", code2, st2)
	}
	if len(after2) == 0 {
		t.Fatal("at-floor unit was not cached")
	}
}

// ---- VAL-DESIRED-003: in-band root-signed rotation, then rogue-bundle reject -

func TestAgentSync_InBandRotationThenRogue(t *testing.T) {
	rootPub, rootPriv, subPub, _ := rootAndSub()
	newSubPub, newSubPriv := syncKey(0x03)

	dir := t.TempDir()
	// Agent pins ROOT + old sub-key only.
	writeTrust(t, dir, pinnedTrust(rootPub, subPub, 5), 5)

	// A DesiredState signed by the NEW sub-key, delivered via a root-signed Trust.
	rootBundle := wire.TrustBundle{
		RootKeyID: "root-1",
		Keys: []wire.KeyRef{
			{ID: "root-1", Pub: rootPub, NotAfter: farFuture, Role: "root"},
			{ID: "subkey-2", Pub: newSubPub, NotAfter: farFuture, Role: "subkey"},
		},
	}
	if err := rootBundle.Sign(rootPriv); err != nil {
		t.Fatal(err)
	}
	rot := syncUnit(20)
	rot.Trust = &rootBundle
	rot = mustSign(rot, "subkey-2", newSubPriv)

	srv := (&desiredHTTP{unit: rot}).serve()
	code, st, after := runSync(t, srv.URL, dir)
	srv.Close()
	if code != 0 || st["code"] != "ok" {
		t.Fatalf("in-band rotation rejected: code=%d status=%v", code, st)
	}
	if len(after) == 0 {
		t.Fatal("rotated unit not cached")
	}
	// The agent persisted the rotated sub-key into trust.json.
	tb, _ := os.ReadFile(filepath.Join(dir, trustPinFile))
	var tp trustPins
	json.Unmarshal(tb, &tp)
	has2 := false
	for _, k := range tp.Keys {
		if k.ID == "subkey-2" {
			has2 = true
		}
	}
	if !has2 {
		t.Fatal("rotated sub-key not persisted to trust.json")
	}

	// Negative: a Trust bundle signed by a NON-root key is rejected wholesale.
	dir2 := t.TempDir()
	writeTrust(t, dir2, pinnedTrust(rootPub, subPub, 5), 5)
	_, notRootPriv := syncKey(0x09)
	badBundle := wire.TrustBundle{RootKeyID: "root-1", Keys: []wire.KeyRef{{ID: "subkey-2", Pub: newSubPub, NotAfter: farFuture, Role: "subkey"}}}
	if err := badBundle.Sign(notRootPriv); err != nil {
		t.Fatal(err)
	}
	rogue := syncUnit(20)
	rogue.Trust = &badBundle
	rogue = mustSign(rogue, "subkey-2", newSubPriv)
	srv2 := (&desiredHTTP{unit: rogue}).serve()
	defer srv2.Close()
	code2, st2, after2 := runSync(t, srv2.URL, dir2)
	if code2 == 0 || st2["code"] != "policy_sig_invalid" {
		t.Fatalf("rogue trust bundle accepted: code=%d status=%v", code2, st2)
	}
	if len(after2) != 0 {
		t.Fatal("rogue unit was cached")
	}
}
