package main

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"

	"tokenomics/internal/selfupdate"
	"tokenomics/internal/sign"
	"tokenomics/internal/wire"
)

// ---- reconcileRelease rig --------------------------------------------------
//
// These tests drive the release-drift dispatch (DesiredState.Release → the
// resident run loop) through its two package seams — newReleaseUpdater and
// pushReport — so NO live network is touched. The signature gate (VerifyRelease)
// runs for real against on-disk trust pins seeded by writeTrust.

// fakeRelUpdater is the in-memory releaseUpdater the loop tests inject in place of
// the GitHub channel. It records calls and can simulate resolve/apply failures.
type fakeRelUpdater struct {
	relErr, applyErr error
	releaseForCalls  int
	applyCalls       int
	lastVer          string
	lastApplied      *selfupdate.Release
}

func (f *fakeRelUpdater) ReleaseFor(_ context.Context, v string) (*selfupdate.Release, error) {
	f.releaseForCalls++
	f.lastVer = v
	if f.relErr != nil {
		return nil, f.relErr
	}
	return &selfupdate.Release{Version: v, AssetName: "a", AssetURL: "u", ChecksumURL: "c"}, nil
}

func (f *fakeRelUpdater) Apply(_ context.Context, rel *selfupdate.Release) error {
	f.applyCalls++
	f.lastApplied = rel
	return f.applyErr
}

// relTestRig wires version + both seams for one reconcile test and restores them.
type relTestRig struct {
	fake   *fakeRelUpdater
	pushes int
}

func newRelRig(t *testing.T, runningVersion string) *relTestRig {
	t.Helper()
	rig := &relTestRig{fake: &fakeRelUpdater{}}

	origV := version
	version = runningVersion
	origU := newReleaseUpdater
	newReleaseUpdater = func() releaseUpdater { return rig.fake }
	origP := pushReport
	pushReport = func(_, _, _ string, _ bool, _ []byte, _, _ *os.File) { rig.pushes++ }
	t.Cleanup(func() {
		version = origV
		newReleaseUpdater = origU
		pushReport = origP
	})
	return rig
}

// signedPtr builds a ROOT-signed ReleasePtr (version|sha256|ring canonical bytes).
func signedPtr(priv ed25519.PrivateKey, version, sha, ring string) *wire.ReleasePtr {
	msg := []byte(version + "|" + sha + "|" + ring)
	return &wire.ReleasePtr{Version: version, SHA256: sha, Ring: ring, Sig: ed25519.Sign(priv, msg)}
}

// runReconcile drives reconcileRelease once and returns the emitted JSON status
// lines (stdout), one map per line.
func runReconcile(t *testing.T, ptr *wire.ReleasePtr, stateDir string, dryRun, allowDowngrade bool, st *loopState) []map[string]any {
	t.Helper()
	outF, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer outF.Close()
	errF, _ := os.CreateTemp(t.TempDir(), "err")
	defer errF.Close()

	reconcileRelease(ptr, "https://host:8443", stateDir, "dev1", true, dryRun, allowDowngrade, st, outF, errF)

	b, _ := os.ReadFile(outF.Name())
	var lines []map[string]any
	for _, ln := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if ln == "" {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(ln), &m); err != nil {
			t.Fatalf("bad status line %q: %v", ln, err)
		}
		lines = append(lines, m)
	}
	return lines
}

// trustDir seeds a state dir whose trust.json pins rootPub as a ROOT anchor.
func trustDir(t *testing.T, rootPub ed25519.PublicKey) string {
	t.Helper()
	dir := t.TempDir()
	writeTrust(t, dir, []wire.KeyRef{{ID: "root-1", Pub: rootPub, NotAfter: farFuture, Role: sign.RoleRoot}}, 0)
	return dir
}

// codes flattens the "code" field of each emitted status line.
func codes(lines []map[string]any) []string {
	out := make([]string, 0, len(lines))
	for _, m := range lines {
		if c, ok := m["code"].(string); ok {
			out = append(out, c)
		}
	}
	return out
}

func hasCode(lines []map[string]any, code string) bool {
	for _, c := range codes(lines) {
		if c == code {
			return true
		}
	}
	return false
}

// ---- tests -----------------------------------------------------------------

// A nil (empty) release pointer is a forward-tolerant no-op: no updater call, no
// output, loop untouched.
func TestReconcileRelease_NilPointer_NoOp(t *testing.T) {
	rig := newRelRig(t, "1.0.0")
	st := &loopState{}
	lines := runReconcile(t, nil, t.TempDir(), false, false, st)
	if len(lines) != 0 {
		t.Errorf("nil pointer should emit nothing, got %v", lines)
	}
	if rig.fake.releaseForCalls != 0 || rig.fake.applyCalls != 0 {
		t.Errorf("nil pointer should not touch the updater: %+v", rig.fake)
	}
}

// A pinned version NEWER than running, with a valid ROOT signature, drives
// ReleaseFor→Apply, binds the swap to the signed digest, marks updatedTo, and
// pushes a post-converge report.
func TestReconcileRelease_NewerValid_Updates(t *testing.T) {
	pub, priv := syncKey(0x11)
	rig := newRelRig(t, "1.0.0")
	dir := trustDir(t, pub)
	ptr := signedPtr(priv, "1.1.0", "authorizedsha256", "stable")

	st := &loopState{}
	lines := runReconcile(t, ptr, dir, false, false, st)

	if rig.fake.applyCalls != 1 {
		t.Fatalf("Apply calls = %d, want 1", rig.fake.applyCalls)
	}
	if rig.fake.lastApplied == nil || rig.fake.lastApplied.WantSHA256 != "authorizedsha256" {
		t.Errorf("swap not bound to the signed digest: %+v", rig.fake.lastApplied)
	}
	if st.updatedTo != "1.1.0" {
		t.Errorf("updatedTo = %q, want 1.1.0", st.updatedTo)
	}
	if rig.pushes != 1 {
		t.Errorf("expected 1 post-converge report, got %d", rig.pushes)
	}
	if !hasCode(lines, "release-updated") {
		t.Errorf("expected release-updated status, got %v", codes(lines))
	}
}

// A pinned version OLDER than running is refused by default (forward-only) and the
// updater is never touched.
func TestReconcileRelease_DowngradeRefused(t *testing.T) {
	pub, priv := syncKey(0x22)
	rig := newRelRig(t, "1.0.0")
	dir := trustDir(t, pub)
	ptr := signedPtr(priv, "0.9.0", "sha", "stable")

	st := &loopState{}
	lines := runReconcile(t, ptr, dir, false, false, st)

	if rig.fake.releaseForCalls != 0 {
		t.Errorf("downgrade must not resolve/download: %+v", rig.fake)
	}
	if !hasCode(lines, "release_downgrade_refused") {
		t.Errorf("expected release_downgrade_refused, got %v", codes(lines))
	}
}

// --allow-downgrade lets an older pinned version proceed to resolve+apply.
func TestReconcileRelease_DowngradeAllowed(t *testing.T) {
	pub, priv := syncKey(0x23)
	rig := newRelRig(t, "1.0.0")
	dir := trustDir(t, pub)
	ptr := signedPtr(priv, "0.9.0", "sha", "stable")

	st := &loopState{}
	runReconcile(t, ptr, dir, false, true, st)

	if rig.fake.applyCalls != 1 {
		t.Errorf("allow-downgrade should apply, calls=%d", rig.fake.applyCalls)
	}
	if st.updatedTo != "0.9.0" {
		t.Errorf("updatedTo = %q, want 0.9.0", st.updatedTo)
	}
}

// A pointer whose signature does NOT chain to a pinned ROOT key is refused
// (release_sig_invalid) BEFORE any download — a forged/sub-key-only pointer never
// swaps a binary.
func TestReconcileRelease_BadSig_Refused(t *testing.T) {
	pub, _ := syncKey(0x31)
	_, wrongPriv := syncKey(0x99) // signs, but this key is NOT the pinned root
	rig := newRelRig(t, "1.0.0")
	dir := trustDir(t, pub)
	ptr := signedPtr(wrongPriv, "1.2.0", "sha", "stable")

	st := &loopState{}
	lines := runReconcile(t, ptr, dir, false, false, st)

	if rig.fake.releaseForCalls != 0 {
		t.Errorf("unverified pointer must not download: %+v", rig.fake)
	}
	if !hasCode(lines, sign.CodeReleaseInvalid) {
		t.Errorf("expected %s, got %v", sign.CodeReleaseInvalid, codes(lines))
	}
}

// A resolve/download failure is REPORTED but keeps the loop alive: updatedTo stays
// empty and the NEXT tick retries (the failure is transient, not terminal).
func TestReconcileRelease_UpdaterFailure_LoopSurvivesAndRetries(t *testing.T) {
	pub, priv := syncKey(0x41)
	rig := newRelRig(t, "1.0.0")
	rig.fake.relErr = errors.New("network down")
	dir := trustDir(t, pub)
	ptr := signedPtr(priv, "1.1.0", "sha", "stable")

	st := &loopState{}
	lines := runReconcile(t, ptr, dir, false, false, st)
	if !hasCode(lines, "release_update_failed") {
		t.Errorf("expected release_update_failed, got %v", codes(lines))
	}
	if st.updatedTo != "" {
		t.Errorf("a failed update must NOT record updatedTo, got %q", st.updatedTo)
	}

	// Next tick: still retries (not silenced as terminal).
	runReconcile(t, ptr, dir, false, false, st)
	if rig.fake.releaseForCalls != 2 {
		t.Errorf("failure should retry next tick, releaseForCalls=%d want 2", rig.fake.releaseForCalls)
	}
}

// When the fleet pins the CURRENT running version it is steady state: no
// download, and release-current is logged exactly ONCE across ticks.
func TestReconcileRelease_Current_ReportsOnce(t *testing.T) {
	pub, priv := syncKey(0x51)
	rig := newRelRig(t, "1.0.0")
	dir := trustDir(t, pub)
	ptr := signedPtr(priv, "1.0.0", "sha", "stable")

	st := &loopState{}
	first := runReconcile(t, ptr, dir, false, false, st)
	if !hasCode(first, "release-current") {
		t.Errorf("expected release-current, got %v", codes(first))
	}
	second := runReconcile(t, ptr, dir, false, false, st)
	if len(second) != 0 {
		t.Errorf("steady-state pointer should not re-log, got %v", codes(second))
	}
	if rig.fake.releaseForCalls != 0 {
		t.Errorf("current version must not download: %+v", rig.fake)
	}
}

// --dry-run authorizes and reports release-would-update but never swaps.
func TestReconcileRelease_DryRun_NoSwap(t *testing.T) {
	pub, priv := syncKey(0x61)
	rig := newRelRig(t, "1.0.0")
	dir := trustDir(t, pub)
	ptr := signedPtr(priv, "1.1.0", "sha", "stable")

	st := &loopState{}
	lines := runReconcile(t, ptr, dir, true /*dryRun*/, false, st)
	if rig.fake.applyCalls != 0 {
		t.Errorf("dry-run must not apply, calls=%d", rig.fake.applyCalls)
	}
	if !hasCode(lines, "release-would-update") {
		t.Errorf("expected release-would-update, got %v", codes(lines))
	}
}

// Wiring proof: a full runTick reads the cached DesiredState and threads its
// Release pointer into reconcileRelease — a server-pinned release is NOTICED and
// the updater invoked, independent of the policy-apply trigger (Version 0 here
// means desiredAdvanced never fires). The unreachable server makes the sync leg a
// harmless no-op.
func TestRunTick_NoticesReleasePointer(t *testing.T) {
	pub, priv := syncKey(0x81)
	rig := newRelRig(t, "1.0.0")
	dir := trustDir(t, pub)
	if err := cacheDesired(dir, wire.DesiredState{Version: 0, Release: signedPtr(priv, "1.1.0", "authsha", "stable")}); err != nil {
		t.Fatal(err)
	}

	outF, _ := os.CreateTemp(t.TempDir(), "out")
	defer outF.Close()
	errF, _ := os.CreateTemp(t.TempDir(), "err")
	defer errF.Close()

	st := &loopState{}
	runTick("https://127.0.0.1:1", dir, "dev1", true, false, false, 0, st, outF, errF)

	if rig.fake.applyCalls != 1 {
		t.Fatalf("runTick did not thread the cached Release into the updater: applyCalls=%d", rig.fake.applyCalls)
	}
	if st.updatedTo != "1.1.0" {
		t.Errorf("updatedTo = %q, want 1.1.0", st.updatedTo)
	}
}

// Once a swap is staged (updatedTo set, restart pending) the same pointer is a
// no-op — identical bytes are not re-downloaded every tick.
func TestReconcileRelease_AlreadyStaged_NoRedownload(t *testing.T) {
	pub, priv := syncKey(0x71)
	rig := newRelRig(t, "1.0.0")
	dir := trustDir(t, pub)
	ptr := signedPtr(priv, "1.1.0", "sha", "stable")

	st := &loopState{updatedTo: "1.1.0"}
	lines := runReconcile(t, ptr, dir, false, false, st)
	if len(lines) != 0 {
		t.Errorf("staged pointer should emit nothing, got %v", codes(lines))
	}
	if rig.fake.releaseForCalls != 0 {
		t.Errorf("staged pointer must not re-download: %+v", rig.fake)
	}
}
