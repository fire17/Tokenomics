package main

import (
	"strings"
	"testing"
)

// VAL-DEV-RELOAD-001: the dev-mode re-exec argv preserves the original flags,
// forces --dev (so the reloaded process stays in dev-mode even when it was toggled
// on at runtime rather than via the flag), adds --reloaded (so the fresh process
// raises the reload banner), and sets --resume-view to the current view — replacing
// any prior --resume-view/--dev/--reloaded so they never accumulate.
func TestReloadArgs_RoundTrip(t *testing.T) {
	got := reloadArgs([]string{"/bin/tokenomics", "--tui", "--font", "roman"}, "menu")
	want := []string{"/bin/tokenomics", "--tui", "--font", "roman", "--dev", "--reloaded", "--resume-view=menu"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("reloadArgs = %v, want %v", got, want)
	}

	// A prior --dev, --reloaded and --resume-view are dropped and re-added once each
	// (no accumulation across successive reloads).
	got = reloadArgs([]string{"/bin/tokenomics", "--dev", "--reloaded", "--resume-view=compare", "--inline"}, "rating")
	want = []string{"/bin/tokenomics", "--inline", "--dev", "--reloaded", "--resume-view=rating"}
	if strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("reloadArgs (dedup) = %v, want %v", got, want)
	}

	// Exactly one of each control flag ends up present.
	if n := countPrefix(got, "--resume-view"); n != 1 {
		t.Errorf("want exactly one --resume-view, got %d", n)
	}
	if n := countExact(got, "--dev"); n != 1 {
		t.Errorf("want exactly one --dev, got %d", n)
	}
	if n := countExact(got, "--reloaded"); n != 1 {
		t.Errorf("want exactly one --reloaded, got %d", n)
	}
}

func countPrefix(ss []string, p string) (n int) {
	for _, s := range ss {
		if strings.HasPrefix(s, p) {
			n++
		}
	}
	return n
}

func countExact(ss []string, x string) (n int) {
	for _, s := range ss {
		if s == x {
			n++
		}
	}
	return n
}
