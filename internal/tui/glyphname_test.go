package tui

import (
	"strings"
	"testing"
)

// #50: bannerPrefixNames stays in sync with bannerPrefixes so every glyph has a
// human name for the footer legend.
func TestBannerPrefixNames_InSync(t *testing.T) {
	if len(bannerPrefixNames) != len(bannerPrefixes) {
		t.Fatalf("names/glyphs desynced: %d names vs %d glyphs", len(bannerPrefixNames), len(bannerPrefixes))
	}
	if bannerPrefixName(0) != "" {
		t.Errorf("index 0 (none) should have no name, got %q", bannerPrefixName(0))
	}
	for i := 1; i < len(bannerPrefixes); i++ {
		if bannerPrefixName(i) == "" {
			t.Errorf("glyph %q (index %d) is missing a name", bannerPrefixes[i].glyph, i)
		}
	}
	if bannerPrefixName(999) != "" {
		t.Error(`out-of-range index should return ""`)
	}
}

// #50: the footer shows the active glyph AND its name next to the font name, and
// omits the glyph segment entirely when no glyph is active.
func TestFooter_ShowsGlyphNameNextToFont(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 200, 40)

	if f := plain(m.footerView()); !strings.Contains(f, "font: ") || strings.Contains(f, "glyph:") {
		t.Errorf("with no glyph active, footer should show font but no glyph segment, got:\n%s", f)
	}

	m = press(m, "t") // activate the first glyph
	want := "glyph: " + bannerPrefixLabel(m.prefixIdx) + " " + bannerPrefixName(m.prefixIdx)
	if f := plain(m.footerView()); !strings.Contains(f, want) {
		t.Errorf("footer should show %q, got:\n%s", want, f)
	}
}
