package tui

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

// VAL-BANNER-PREFIX-001: the prefix cycle is the user's EXACT glyph list, in order,
// with index 0 = none. (Not generic geometric substitutes.)
func TestBannerPrefix_ExactGlyphList(t *testing.T) {
	want := []string{"", "◬", "▲", "▴", "△", "⛬", "⸫", "⁘", "✜", "❖", "◆", "⬢", "✦", "❂", "⧫", "⚡", "◉", "⌬"}
	if len(bannerPrefixes) != len(want) {
		t.Fatalf("prefix count = %d, want %d", len(bannerPrefixes), len(want))
	}
	for i, g := range want {
		if bannerPrefixes[i].glyph != g {
			t.Errorf("prefix[%d] glyph = %q, want %q", i, bannerPrefixes[i].glyph, g)
		}
	}
}

// VAL-BANNER-PREFIX-001: each glyph renders as BIG multi-line roman-style art at the
// requested height (index 0 = none). The art uses roman's own "ink" (o 8 d b P Y),
// not solid unicode blocks.
func TestBannerPrefixArt_BigRomanStyle(t *testing.T) {
	if bannerPrefixArtLines(0, 7) != nil {
		t.Error("prefix index 0 (none) should produce no art")
	}
	for i := 1; i < len(bannerPrefixes); i++ {
		for _, h := range []int{4, 5, 7} {
			a := bannerPrefixArtLines(i, h)
			if len(a) != h {
				t.Errorf("%s at height %d produced %d rows, want %d", bannerPrefixes[i].glyph, h, len(a), h)
			}
		}
		full := bannerPrefixArtLines(i, 7)
		joined := strings.Join(full, "")
		if !strings.ContainsAny(joined, "8odbPY") {
			t.Errorf("%s art should be drawn in roman ink (o/8/d/b/P/Y), got:\n%s", bannerPrefixes[i].glyph, strings.Join(full, "\n"))
		}
		if lipgloss.Width(strings.Join(full, "\n")) < 4 {
			t.Errorf("%s art should be several cells wide (big)", bannerPrefixes[i].glyph)
		}
	}
	// Eyeball the ornate ones beside roman "Tokenomics".
	for _, i := range []int{6, 9, 14, 17} { // ⸫ ❖ ⧫ ⌬
		t.Logf("roman + %s:\n%s", bannerPrefixes[i].glyph, plain(BannerFull("roman", false, i)))
	}
}

// VAL-BANNER-PREFIX-001: the glyph art stitches to the LEFT of the wordmark at the
// same height and widens it (one seamless block, no extra rows).
func TestBannerPrefix_ComposedSeamless(t *testing.T) {
	bare := bannerComposePlain("roman", false, 0)
	withArt := bannerComposePlain("roman", false, 10) // ◆
	if lipgloss.Height(withArt) != lipgloss.Height(bare) {
		t.Errorf("prefix must not change the banner height: bare=%d with=%d", lipgloss.Height(bare), lipgloss.Height(withArt))
	}
	if lipgloss.Width(withArt) <= lipgloss.Width(bare) {
		t.Errorf("prefix should widen the banner: bare=%d with=%d", lipgloss.Width(bare), lipgloss.Width(withArt))
	}
}

// VAL-BANNER-PREFIX-001: 't' cycles the prefix on any screen (global), wraps back to
// none after the full list, shows the real glyph in the footer, and does not disturb
// the font or the ï toggle.
func TestBannerPrefix_CycleKey(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 45
	m.relayout()

	first := mustModel(m.Update(key('t')))
	if first.prefixIdx != 1 {
		t.Fatalf("'t' should advance the prefix index to 1, got %d", first.prefixIdx)
	}
	if first.bannerFont != m.bannerFont || first.dottedI != m.dottedI {
		t.Error("'t' must not change the font or the ï toggle")
	}
	if lbl := bannerPrefixLabel(1); !strings.Contains(plain(first.footerView()), lbl) {
		t.Errorf("footer should show the prefix glyph %q, got:\n%s", lbl, plain(first.footerView()))
	}

	cur := first
	for i := 0; i < len(bannerPrefixes)-1; i++ {
		cur = mustModel(cur.Update(key('t')))
	}
	if cur.prefixIdx != 0 {
		t.Errorf("cycling the full list should wrap back to none, prefixIdx=%d", cur.prefixIdx)
	}
}

// VAL-BANNER-PREFIX-001: 't' works from a non-dashboard view and composes with the
// 'i' dotted wordmark without changing the banner height.
func TestBannerPrefix_GlobalAndWithDotted(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 45
	m.view = viewCompare
	m.dottedI = true

	on := mustModel(m.Update(key('t')))
	if on.prefixIdx != 1 {
		t.Fatal("'t' should cycle from a non-dashboard view too")
	}
	dotted := bannerComposePlain("roman", true, 1)
	if lipgloss.Height(dotted) != lipgloss.Height(bannerComposePlain("roman", true, 0)) {
		t.Error("prefix should not change the dotted banner height")
	}
}
