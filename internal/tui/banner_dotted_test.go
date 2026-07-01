package tui

import (
	"strings"
	"testing"
)

// VAL-BANNER-TEXT-001: the dotted banner variant renders best-effort (no crash),
// carries the diaeresis dots the plain banner lacks, and keeps the ASCII wordmark
// intact — go-figure is never handed the non-ASCII ï.
func TestBannerDotted_RendersDiaeresis(t *testing.T) {
	for _, font := range CuratedFonts {
		plainB := plain(BannerWithFont(font))
		dottedB := plain(BannerWithFontDotted(font))

		if dottedB == plainB {
			t.Errorf("font %q: dotted banner should differ from the plain banner", font)
		}
		if !strings.ContainsRune(dottedB, diaeresisMark) {
			t.Errorf("font %q: dotted banner should contain the diaeresis mark %q, got:\n%s", font, string(diaeresisMark), dottedB)
		}
		// The plain banner must NOT carry the mark (so the toggle is a real change).
		if strings.ContainsRune(plainB, diaeresisMark) {
			t.Errorf("font %q: plain banner unexpectedly contains the diaeresis mark", font)
		}
	}
	// Eyeball the default font's dotted banner in verbose runs.
	t.Logf("dotted banner (alligator2):\n%s", plain(BannerWithFontDotted(DefaultBannerFont)))
}

// VAL-BANNER-TEXT-001: the 'i' key toggles the banner wordmark on any screen (a
// global toggle) and re-lays-out; a second press returns to the plain wordmark.
// It must NOT disturb the 'f' font cycle.
func TestBannerDotted_ToggleKey(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 45
	m.relayout()

	// Count the diaeresis marks in the whole header: the KPI strip already uses the
	// same mid-dot as a separator, so the toggle is proven by the banner ADDING
	// marks, not by their bare presence.
	before := plain(m.headerView())
	beforeN := strings.Count(before, string(diaeresisMark))

	on := mustModel(m.Update(key('i')))
	if !on.dottedI {
		t.Fatal("'i' should toggle the dotted wordmark on")
	}
	after := plain(on.headerView())
	if after == before {
		t.Error("'i' should change the rendered banner")
	}
	if afterN := strings.Count(after, string(diaeresisMark)); afterN <= beforeN {
		t.Errorf("dotted banner should ADD diaeresis marks: before=%d after=%d", beforeN, afterN)
	}

	// The font is unchanged by the 'i' toggle (no collision with 'f').
	if on.bannerFont != m.bannerFont {
		t.Errorf("'i' must not change the banner font: %q → %q", m.bannerFont, on.bannerFont)
	}

	// A second press returns to the plain wordmark (mark count back to baseline).
	off := mustModel(on.Update(key('i')))
	if off.dottedI {
		t.Error("second 'i' should toggle back to the plain wordmark")
	}
	if got := strings.Count(plain(off.headerView()), string(diaeresisMark)); got != beforeN {
		t.Errorf("plain wordmark mark count = %d, want baseline %d", got, beforeN)
	}
}

// VAL-BANNER-TEXT-001: the toggle works from any view (it is global) and an
// unknown font degrades safely (never crashes) in the dotted path too.
func TestBannerDotted_GlobalAndSafe(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 45
	m.bannerFont = "no-such-font" // ResolveFont falls back to the default
	m.view = viewMenu

	baseN := strings.Count(plain(m.headerView()), string(diaeresisMark))
	on := mustModel(m.Update(key('i')))
	if !on.dottedI {
		t.Fatal("'i' should toggle from a non-dashboard view too")
	}
	// Must not panic/crash and must still add diaeresis marks with the fallback font.
	if got := strings.Count(plain(on.headerView()), string(diaeresisMark)); got <= baseN {
		t.Error("dotted banner should render with an unknown font (safe fallback)")
	}
}
