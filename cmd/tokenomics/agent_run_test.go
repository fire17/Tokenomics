package main

import (
	"os"
	"testing"
	"time"

	"tokenomics/internal/wire"
)

// desiredAdvanced is the single desired-change trigger (the unified nudge
// dispatch): apply only when the cached version is newer than what we converged.
func TestDesiredAdvanced_Trigger(t *testing.T) {
	cases := []struct {
		name        string
		ver         uint64
		have        bool
		lastApplied uint64
		want        bool
	}{
		{"no cache", 5, false, 0, false},
		{"first apply", 3, true, 0, true},
		{"unchanged", 3, true, 3, false},
		{"advanced", 4, true, 3, true},
		{"stale (below last)", 2, true, 3, false},
	}
	for _, c := range cases {
		got := desiredAdvanced(wire.DesiredState{Version: c.ver}, c.have, c.lastApplied)
		if got != c.want {
			t.Errorf("%s: desiredAdvanced=%v want %v", c.name, got, c.want)
		}
	}
}

// inRenewalWindow: within window → true; far off → false; already expired → false.
func TestInRenewalWindow(t *testing.T) {
	now := time.Date(2026, 7, 9, 12, 0, 0, 0, time.UTC)
	window := 7 * 24 * time.Hour

	dirDue := t.TempDir()
	writeDevCert(t, dirDue, now.Add(3*24*time.Hour)) // expires in 3d → inside 7d window
	if !inRenewalWindow(dirDue, now, window) {
		t.Error("cert expiring in 3d should be in the 7d renewal window")
	}

	dirFar := t.TempDir()
	writeDevCert(t, dirFar, now.Add(20*24*time.Hour)) // 20d out → not yet
	if inRenewalWindow(dirFar, now, window) {
		t.Error("cert expiring in 20d should NOT be in the 7d window")
	}

	dirDead := t.TempDir()
	writeDevCert(t, dirDead, now.Add(-time.Hour)) // already expired → renew is moot
	if inRenewalWindow(dirDead, now, window) {
		t.Error("expired cert should NOT be in the renewal window (re-enroll path)")
	}

	if inRenewalWindow(t.TempDir(), now, window) {
		t.Error("absent cert should be false")
	}
}

// sleepWithJitter stays within [interval, interval*1.25].
func TestSleepWithJitter_Bounds(t *testing.T) {
	base := 4 * time.Second
	for i := 0; i < 100; i++ {
		d := sleepWithJitter(base)
		if d < base || d > base+base/4 {
			t.Fatalf("jittered sleep %v out of [%v, %v]", d, base, base+base/4)
		}
	}
	if sleepWithJitter(0) != 0 {
		t.Error("zero interval should yield zero sleep")
	}
}

func runTmpFiles(t *testing.T) (*os.File, *os.File) {
	t.Helper()
	outF, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	errF, err := os.CreateTemp(t.TempDir(), "err")
	if err != nil {
		t.Fatal(err)
	}
	return outF, errF
}

// Missing --server is a usage error (exit 2) before any work.
func TestRunAgentRun_MissingServerExit2(t *testing.T) {
	outF, errF := runTmpFiles(t)
	if code := runAgentRun([]string{"--once"}, outF, errF); code != 2 {
		t.Fatalf("run without --server exit=%d, want 2", code)
	}
}

// An un-enrolled state dir fails fast (exit 1) — the loop never spins networkless.
func TestRunAgentRun_NotEnrolledExit1(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir()) // empty <config>/agent → no identity
	outF, errF := runTmpFiles(t)
	if code := runAgentRun([]string{"--server", "https://host:8443", "--once"}, outF, errF); code != 1 {
		t.Fatalf("run un-enrolled exit=%d, want 1", code)
	}
}
