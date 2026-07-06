package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// These drive the real CLI entrypoint run() IN-PROCESS via captureRun (temp-file
// stdout/stderr → non-TTY, so the static plain dashboard path is exercised and no
// interactive bubbletea program is launched). They keep the default test lane
// binary-free (VAL-TEST-012) while covering the flag-dispatch surface of run()
// that the segregated PTY suite used to be the only exerciser of.

func TestRun_Version(t *testing.T) {
	hermeticHome(t)
	code, out, _ := captureRun(t, "--version")
	if code != 0 {
		t.Fatalf("--version exit = %d, want 0", code)
	}
	if !strings.Contains(out, "tokenomics ") {
		t.Errorf("--version output = %q, want a version line", out)
	}
}

func TestRun_HelpBothForms(t *testing.T) {
	hermeticHome(t)
	for _, flag := range []string{"--help", "-h"} {
		code, out, _ := captureRun(t, flag)
		if code != 0 {
			t.Errorf("%s exit = %d, want 0", flag, code)
		}
		if !strings.Contains(out, "tokenomics") {
			t.Errorf("%s did not print usage", flag)
		}
	}
}

func TestRun_TuiInlineMutuallyExclusive(t *testing.T) {
	hermeticHome(t)
	code, _, errOut := captureRun(t, "--tui", "--inline")
	if code != 2 {
		t.Fatalf("--tui --inline exit = %d, want 2", code)
	}
	if !strings.Contains(errOut, "mutually exclusive") {
		t.Errorf("expected a mutual-exclusion error, got %q", errOut)
	}
}

func TestRun_UnknownFlagExit2(t *testing.T) {
	hermeticHome(t)
	code, _, _ := captureRun(t, "--definitely-not-a-flag")
	if code != 2 {
		t.Fatalf("unknown flag exit = %d, want 2", code)
	}
}

func TestRun_BareJSON(t *testing.T) {
	hermeticHome(t)
	code, out, _ := captureRun(t, "--json")
	if code != 0 {
		t.Fatalf("--json exit = %d, want 0", code)
	}
	if !strings.HasPrefix(strings.TrimSpace(out), "{") {
		t.Errorf("--json did not emit a JSON object, got: %q", firstN(out, 80))
	}
}

func TestRun_PlainDashboard_NonTTY(t *testing.T) {
	hermeticHome(t)
	// No flags, non-TTY output → the static one-shot plain dashboard, exit 0.
	code, out, _ := captureRun(t)
	if code != 0 {
		t.Fatalf("plain dashboard exit = %d, want 0", code)
	}
	if strings.Contains(out, "NaN") || strings.Contains(out, "+Inf") {
		t.Errorf("plain dashboard produced NaN/Inf: %q", firstN(out, 200))
	}
}

func TestRun_DynamicColorsPlain(t *testing.T) {
	hermeticHome(t)
	code, _, _ := captureRun(t, "--dynamic-colors")
	if code != 0 {
		t.Fatalf("--dynamic-colors exit = %d, want 0", code)
	}
}

func TestRun_ProviderSelection(t *testing.T) {
	hermeticHome(t)
	// A non-default provider id still assembles (empty data → graceful) and exits 0.
	code, _, _ := captureRun(t, "--provider", "ccusage", "--json")
	if code != 0 {
		t.Fatalf("--provider ccusage --json exit = %d, want 0", code)
	}
}

func TestRun_AuthorNeedsTTY(t *testing.T) {
	hermeticHome(t)
	// --author on a non-TTY stdout is refused with exit 2 (cannot drive a form on a pipe).
	code, _, errOut := captureRun(t, "--author")
	if code != 2 {
		t.Fatalf("--author on non-TTY exit = %d, want 2", code)
	}
	if !strings.Contains(errOut, "interactive terminal") {
		t.Errorf("expected an interactive-terminal error, got %q", errOut)
	}
}

// shouldRunQuestionnaire is a pure predicate: (no profile OR reconfigure) AND a TTY.
// (Named _Predicate to avoid clashing with the pty-tagged questionnaire suite's
// own copy of this pure test, which only compiles under -tags pty.)
func TestShouldRunQuestionnaire_Predicate(t *testing.T) {
	cases := []struct {
		exists, reconfigure, tty, want bool
	}{
		{exists: false, reconfigure: false, tty: true, want: true},   // fresh user, interactive
		{exists: false, reconfigure: false, tty: false, want: false}, // fresh user, piped → skip
		{exists: true, reconfigure: false, tty: true, want: false},   // returning user
		{exists: true, reconfigure: true, tty: true, want: true},     // explicit reconfigure
		{exists: true, reconfigure: true, tty: false, want: false},   // reconfigure but piped
	}
	for _, c := range cases {
		if got := shouldRunQuestionnaire(c.exists, c.reconfigure, c.tty); got != c.want {
			t.Errorf("shouldRunQuestionnaire(exists=%v,recfg=%v,tty=%v) = %v, want %v",
				c.exists, c.reconfigure, c.tty, got, c.want)
		}
	}
}

func TestEnvNow(t *testing.T) {
	t.Setenv("TOKENOMICS_NOW", "2026-07-01T12:00:00Z")
	if got := envNow(); !got.Equal(time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)) {
		t.Errorf("envNow = %v, want the pinned instant", got)
	}
	t.Setenv("TOKENOMICS_NOW", "not-a-timestamp")
	if got := envNow(); !got.IsZero() {
		t.Errorf("envNow on bad input = %v, want zero (fall back to wall clock)", got)
	}
	os.Unsetenv("TOKENOMICS_NOW")
	if got := envNow(); !got.IsZero() {
		t.Errorf("envNow unset = %v, want zero", got)
	}
}

func firstN(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
