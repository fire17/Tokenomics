//go:build pty

package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// runPlain execs the binary with piped (non-TTY) stdout so it renders the static
// plain dashboard once, under isolated HOME/XDG dirs, and returns stripped output.
func runPlain(t *testing.T, args ...string) string {
	t.Helper()
	cmd := exec.Command(buildBinary(t), args...)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "XDG_CONFIG_HOME="+t.TempDir(), "TOKENOMICS_NOW="+fixedNow)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("run %v: %v\n%s", args, err, out)
	}
	return ansi.Strip(string(out))
}

// FEATURE B: --font selects the banner font on the real binary. roman renders the
// roman lettering (distinctive 'o' runs) — and is now the DEFAULT (no flag, #44);
// --font alligator2 selects the distinct ':' lettering.
func TestFontFlag_RendersChosenBanner(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping binary exec test in -short mode")
	}
	roman := runPlain(t, "--font", "roman")
	if !strings.Contains(roman, "ooooooooooooo") {
		t.Errorf("--font roman did not render the roman banner:\n%s", firstLines(roman, 8))
	}

	def := runPlain(t)
	if !strings.Contains(def, "ooooooooooooo") {
		t.Errorf("default banner should now be roman (#44):\n%s", firstLines(def, 8))
	}

	allig := runPlain(t, "--font", "alligator2")
	if !strings.Contains(allig, ":::::::::::") {
		t.Errorf("--font alligator2 should render the alligator2 banner:\n%s", firstLines(allig, 8))
	}
}

// FEATURE B: an unknown --font falls back safely (no crash, exit 0) and renders
// the default banner rather than blank/garbage.
func TestFontFlag_UnknownFallsBack(t *testing.T) {
	if testing.Short() {
		t.Skip("skipping binary exec test in -short mode")
	}
	out := runPlain(t, "--font", "totally-not-a-real-font")
	if !strings.Contains(out, "ooooooooooooo") {
		t.Errorf("unknown font should fall back to the default (roman) banner:\n%s", firstLines(out, 8))
	}
}

// firstLines returns the first n lines of s (for compact failure output).
func firstLines(s string, n int) string {
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}
