package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

// VAL-BANNER-TEXT-001: the dotted "Tokenomïcs" variant renders best-effort (no
// crash), adds a native diaeresis at the FONT'S scale — the wordmark grows taller
// by the diaeresis rows and differs from the plain wordmark — and never feeds the
// non-ASCII ï to go-figure.
func TestBannerDotted_NativeDiaeresis(t *testing.T) {
	for _, font := range CuratedFonts {
		plainB := BannerWithFont(font)
		dottedB := BannerWithFontDotted(font)

		if plain(dottedB) == plain(plainB) {
			t.Errorf("font %q: dotted banner should differ from the plain banner", font)
		}
		// The diaeresis is drawn as extra top row(s) at the font's height, so the
		// dotted wordmark is taller than the plain one.
		if lipgloss.Height(dottedB) <= lipgloss.Height(plainB) {
			t.Errorf("font %q: dotted wordmark should be taller (diaeresis rows): plain=%d dotted=%d",
				font, lipgloss.Height(plainB), lipgloss.Height(dottedB))
		}
	}
	t.Logf("dotted banner (alligator2):\n%s", plain(BannerWithFontDotted(DefaultBannerFont)))
	t.Logf("dotted banner (standard):\n%s", plain(BannerWithFontDotted("standard")))
}

// VAL-BANNER-TEXT-001: the 'i' key toggles the wordmark on any screen (global,
// before per-view dispatch), re-lays-out, shows the "ï" footer indicator, and does
// not disturb the font. A second press returns to plain.
func TestBannerDotted_ToggleKey(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 45
	m.relayout()

	before := plain(m.headerView())
	on := mustModel(m.Update(key('i')))
	if !on.dottedI {
		t.Fatal("'i' should toggle the dotted wordmark on")
	}
	if plain(on.headerView()) == before {
		t.Error("'i' should change the rendered banner")
	}
	if !strings.Contains(plain(on.footerView()), "ï") {
		t.Errorf("footer should show the ï indicator when dotted, got:\n%s", plain(on.footerView()))
	}
	if on.bannerFont != m.bannerFont {
		t.Errorf("'i' must not change the banner font: %q → %q", m.bannerFont, on.bannerFont)
	}

	off := mustModel(on.Update(key('i')))
	if off.dottedI {
		t.Error("second 'i' should toggle back to the plain wordmark")
	}
	if strings.Contains(plain(off.footerView()), "ï") {
		t.Error("plain wordmark should drop the ï indicator")
	}
}

// VAL-BANNER-TEXT-001: the toggle works from a non-dashboard view and an unknown
// font degrades safely (never crashes) in the dotted path.
func TestBannerDotted_GlobalAndSafe(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 45
	m.bannerFont = "no-such-font"
	m.view = viewMenu

	on := mustModel(m.Update(key('i')))
	if !on.dottedI {
		t.Fatal("'i' should toggle from a non-dashboard view too")
	}
	if h := lipgloss.Height(BannerWithFontDotted("no-such-font")); h < 1 {
		t.Error("dotted banner should render with an unknown font (safe fallback)")
	}
}
