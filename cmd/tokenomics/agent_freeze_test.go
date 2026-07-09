package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/wire"
)

// ---- fleet-freeze → agent read-only (VAL-AGENT-RUN-001 freeze half) ---------
//
// These drive the kill-switch AGENT half through the same hermetic seams as the
// release tests: an unreachable --server makes sync a harmless no-op, the updater
// and pushReport are stubbed (newRelRig), and the clock is TOKENOMICS_NOW-pinned.
// The observable proof that a frozen tick is READ-ONLY is that the release-drift
// mutation site (reconcileRelease → the updater) is never reached even though a
// newer signed Release pointer is present.

const freezeNow = "2026-07-09T12:00:00Z"

func pinnedNow(t *testing.T) time.Time {
	t.Helper()
	t.Setenv("TOKENOMICS_NOW", freezeNow)
	n, err := time.Parse(time.RFC3339, freezeNow)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// freezeRef builds a FreezeRef expiring ttl from now (negative ttl = already
// expired). Sig is left empty: the enclosing DesiredState.Sig authenticates it.
func freezeRef(now time.Time, id string, ttl time.Duration) *wire.FreezeRef {
	return &wire.FreezeRef{ID: id, TTLExpiresAt: now.Add(ttl)}
}

// TestFreezeActive covers the honor window: an in-window FreezeRef is active; a
// nil freeze, no cache, or a FreezeRef past its TTL is inactive (fail-safe resume).
func TestFreezeActive(t *testing.T) {
	now := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		d    wire.DesiredState
		have bool
		want bool
	}{
		{"no cache", wire.DesiredState{Freeze: freezeRef(now, "f", time.Hour)}, false, false},
		{"nil freeze", wire.DesiredState{}, true, false},
		{"in-window", wire.DesiredState{Freeze: freezeRef(now, "f", time.Hour)}, true, true},
		{"expired ttl", wire.DesiredState{Freeze: freezeRef(now, "f", -time.Minute)}, true, false},
		{"exactly at ttl", wire.DesiredState{Freeze: freezeRef(now, "f", 0)}, true, false}, // now.Before(now) == false
	}
	for _, c := range cases {
		if got := freezeActive(c.d, c.have, now); got != c.want {
			t.Errorf("%s: freezeActive=%v want %v", c.name, got, c.want)
		}
	}
}

// tickLines drives one runTick against an unreachable server and returns the
// emitted JSON status lines (stdout appended across calls when the same files are
// reused). Here each call gets fresh files.
func tickLines(t *testing.T, server, dir string, dryRun bool, st *loopState) []map[string]any {
	t.Helper()
	outF, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer outF.Close()
	errF, _ := os.CreateTemp(t.TempDir(), "err")
	defer errF.Close()

	runTick(server, dir, "dev1", true, dryRun, false, 0, st, outF, errF)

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

// A frozen tick is READ-ONLY: even with a NEWER signed Release pointer cached, the
// updater is never touched (mutation skipped), and the freeze edge is logged once
// with a single post-transition report.
func TestRunTick_Frozen_SkipsMutations_LogsOnce(t *testing.T) {
	now := pinnedNow(t)
	pub, priv := syncKey(0x91)
	rig := newRelRig(t, "1.0.0")
	dir := trustDir(t, pub)

	// Newer Release pointer present (would drive an update) + an in-window freeze.
	d := wire.DesiredState{
		Version: 0, // desiredAdvanced never fires; the observable is the Release skip
		Release: signedPtr(priv, "1.1.0", "authsha", "stable"),
		Freeze:  freezeRef(now, "freeze-abc", time.Hour),
	}
	if err := cacheDesired(dir, d); err != nil {
		t.Fatal(err)
	}

	st := &loopState{}
	first := tickLines(t, "https://127.0.0.1:1", dir, false, st)

	if rig.fake.releaseForCalls != 0 || rig.fake.applyCalls != 0 {
		t.Fatalf("frozen tick touched the updater (read-only violated): %+v", rig.fake)
	}
	if !hasCode(first, "frozen-read-only") {
		t.Fatalf("expected frozen-read-only status, got %v", codes(first))
	}
	if !st.frozen {
		t.Error("loopState.frozen should latch true while frozen")
	}
	if rig.pushes != 1 {
		t.Errorf("freeze edge should push exactly one report, got %d", rig.pushes)
	}

	// Second frozen tick: still read-only, but the edge is NOT re-logged and no new
	// report fires (once per transition, not per tick).
	second := tickLines(t, "https://127.0.0.1:1", dir, false, st)
	if hasCode(second, "frozen-read-only") {
		t.Errorf("frozen edge re-logged on a steady frozen tick: %v", codes(second))
	}
	if rig.pushes != 1 {
		t.Errorf("steady frozen tick pushed another report, pushes=%d", rig.pushes)
	}
	if rig.fake.applyCalls != 0 {
		t.Errorf("steady frozen tick touched the updater: %+v", rig.fake)
	}
}

// Unfreeze (TTL expiry) resumes normal ticks: the lift is logged once and the
// release-drift mutation site runs again (updater invoked).
func TestRunTick_Unfreeze_ResumesMutations(t *testing.T) {
	now := pinnedNow(t)
	pub, priv := syncKey(0x92)
	rig := newRelRig(t, "1.0.0")
	dir := trustDir(t, pub)

	// Freeze already expired + a newer Release pointer waiting to converge.
	d := wire.DesiredState{
		Version: 0,
		Release: signedPtr(priv, "1.1.0", "authsha", "stable"),
		Freeze:  freezeRef(now, "freeze-old", -time.Minute),
	}
	if err := cacheDesired(dir, d); err != nil {
		t.Fatal(err)
	}

	st := &loopState{frozen: true} // was frozen on the previous tick
	lines := tickLines(t, "https://127.0.0.1:1", dir, false, st)

	if !hasCode(lines, "freeze-lifted") {
		t.Fatalf("resume should log freeze-lifted, got %v", codes(lines))
	}
	if st.frozen {
		t.Error("loopState.frozen should clear on resume")
	}
	if rig.fake.applyCalls != 1 {
		t.Fatalf("resumed tick must converge the release again, applyCalls=%d", rig.fake.applyCalls)
	}
}

// Forward-tolerance: a DesiredState signed BEFORE the freeze field existed omits
// "freeze" from its canonical bytes (json omitempty), so an old signed unit
// verifies identically and freezeActive is false — additive, not breaking.
func TestFreeze_ForwardTolerant_OmitEmpty(t *testing.T) {
	b, err := wire.DesiredState{Version: 3}.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "freeze") {
		t.Fatalf("nil Freeze must not appear in canonical signing bytes: %s", b)
	}
	if freezeActive(wire.DesiredState{Version: 3}, true, time.Now()) {
		t.Error("a unit with no freeze must be inactive")
	}
}
