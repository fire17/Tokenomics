package tui

import (
	"testing"

	"tokenomics/internal/core/recoverride"
)

func TestCycleStatusRing(t *testing.T) {
	cases := []struct {
		cur       string
		wantNext  string
		wantClear bool
	}{
		{"", recoverride.StatusNotInstalled, false}, // AUTO → not-installed
		{recoverride.StatusNotInstalled, recoverride.StatusAvailable, false},
		{recoverride.StatusAvailable, recoverride.StatusActive, false},
		{recoverride.StatusActive, "", true}, // active → AUTO(clear)
	}
	for _, c := range cases {
		got, clear := cycleStatus(c.cur)
		if got != c.wantNext || clear != c.wantClear {
			t.Errorf("cycleStatus(%q) = (%q,%v), want (%q,%v)", c.cur, got, clear, c.wantNext, c.wantClear)
		}
	}
}

func TestRecStatusDotShades(t *testing.T) {
	// Detected vs user active must render distinct styles (different-but-close green).
	dg, ds := recStatusDot(recoverride.Effective{Effective: recoverride.StatusActive, Origin: recoverride.OriginDetected})
	ug, us := recStatusDot(recoverride.Effective{Effective: recoverride.StatusActive, Origin: recoverride.OriginUser})
	if dg != "●" || ug != "●" {
		t.Fatalf("active glyphs = %q/%q, want ●", dg, ug)
	}
	if ds.Render("x") == us.Render("x") {
		t.Error("detected and user active shades render identically; must differ")
	}
	// Not-installed is a dim open circle regardless of origin.
	g, _ := recStatusDot(recoverride.Effective{Effective: recoverride.StatusNotInstalled, Origin: recoverride.OriginUser})
	if g != "○" {
		t.Errorf("not-installed glyph = %q, want ○", g)
	}
}
