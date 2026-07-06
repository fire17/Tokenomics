package main

import (
	"strings"
	"testing"
)

// TestProfile_GetSetRoundTrip drives the headless profile control surface
// end-to-end through run() on a hermetic HOME/XDG: set on a fresh machine (no
// profile yet), read back a float/bool/int, and exercise the error paths — the
// CLI half of Goal 3b for UI + identity preferences.
func TestProfile_GetSetRoundTrip(t *testing.T) {
	hermeticHome(t)

	// keys lists the settable surface (>= the display + identity fields).
	code, out, errOut := captureRun(t, "profile", "keys")
	if code != 0 {
		t.Fatalf("profile keys exit=%d stderr=%s", code, errOut)
	}
	for _, want := range []string{"hue_shift", "banner_font", "baseline_model", "watch_interval_sec"} {
		if !strings.Contains(out, want) {
			t.Errorf("profile keys missing %q:\n%s", want, out)
		}
	}

	// set on a fresh machine (no profile.json yet) must succeed.
	if code, _, errOut = captureRun(t, "profile", "set", "hue_shift", "12.5"); code != 0 {
		t.Fatalf("profile set hue_shift exit=%d stderr=%s", code, errOut)
	}
	if _, v, _ := captureRun(t, "profile", "get", "hue_shift"); strings.TrimSpace(v) != "12.5" {
		t.Errorf("get hue_shift = %q, want 12.5", strings.TrimSpace(v))
	}

	// bool accepts on/off; int and string round-trip.
	captureRun(t, "profile", "set", "banner_dotted_i", "on")
	if _, v, _ := captureRun(t, "profile", "get", "banner_dotted_i"); strings.TrimSpace(v) != "true" {
		t.Errorf("get banner_dotted_i = %q, want true", strings.TrimSpace(v))
	}
	captureRun(t, "profile", "set", "baseline_model", "claude-opus-4-8")
	if _, v, _ := captureRun(t, "profile", "get", "baseline_model"); strings.TrimSpace(v) != "claude-opus-4-8" {
		t.Errorf("get baseline_model = %q, want claude-opus-4-8", strings.TrimSpace(v))
	}

	// list emits JSON containing the persisted value.
	_, dump, _ := captureRun(t, "profile", "list")
	if !strings.Contains(dump, "12.5") {
		t.Errorf("profile list missing persisted hue_shift:\n%s", dump)
	}

	// error paths: bad int → 2, unknown key → 2, bad bool → 2.
	if code, _, _ = captureRun(t, "profile", "set", "watch_interval_sec", "xx"); code != 2 {
		t.Errorf("set bad int exit=%d, want 2", code)
	}
	if code, _, _ = captureRun(t, "profile", "get", "nope"); code != 2 {
		t.Errorf("get unknown key exit=%d, want 2", code)
	}
	if code, _, _ = captureRun(t, "profile", "set", "banner_dotted_i", "maybe"); code != 2 {
		t.Errorf("set bad bool exit=%d, want 2", code)
	}
}
