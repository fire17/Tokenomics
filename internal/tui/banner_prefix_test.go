package tui

import (
	"strings"
	"testing"
)

// VAL-BANNER-PREFIX-001: withBannerPrefix places the raw glyph as a left accent
// beside the multi-line banner without feeding it to go-figure; the empty (none)
// prefix leaves the banner unchanged.
func TestBannerPrefix_Compose(t *testing.T) {
	banner := BannerWithFont(DefaultBannerFont)
	if got := withBannerPrefix(banner, ""); got != banner {
		t.Error("empty prefix should return the banner unchanged")
	}
	withGlyph := withBannerPrefix(banner, "◆")
	if !strings.Contains(plain(withGlyph), "◆") {
		t.Errorf("prefixed banner should contain the glyph, got:\n%s", plain(withGlyph))
	}
	// The banner lettering survives (still multi-line, same height family).
	if lines := strings.Count(withGlyph, "\n"); lines < 3 {
		t.Errorf("prefixed banner should keep the multi-line lettering, got %d newlines", lines)
	}
	// bannerPrefixGlyph wraps and index 0 is "none".
	if bannerPrefixGlyph(0) != "" {
		t.Error("prefix index 0 should be the none state")
	}
	if bannerPrefixGlyph(len(bannerPrefixes)) != "" {
		t.Error("prefix index should wrap around to none")
	}
}

// VAL-BANNER-PREFIX-001: the 't' key cycles the prefix glyph on any screen (a
// global cycle), re-lays-out, wraps back to none after the full list, and does not
// disturb the font or the 'i' wordmark toggle.
func TestBannerPrefix_CycleKey(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 45
	m.relayout()

	if strings.ContainsAny(plain(m.headerView()), strings.Join(bannerPrefixes[1:], "")) {
		t.Fatal("banner should start with no prefix glyph")
	}

	first := mustModel(m.Update(key('t')))
	if first.prefixIdx != 1 {
		t.Fatalf("'t' should advance the prefix index to 1, got %d", first.prefixIdx)
	}
	if first.bannerFont != m.bannerFont || first.dottedI != m.dottedI {
		t.Error("'t' must not change the font or the ï toggle")
	}
	if !strings.Contains(plain(first.headerView()), bannerPrefixes[1]) {
		t.Errorf("cycled banner should show glyph %q, got:\n%s", bannerPrefixes[1], plain(first.headerView()))
	}

	// Cycle the rest of the way and confirm it wraps back to none.
	cur := first
	for i := 0; i < len(bannerPrefixes)-1; i++ {
		cur = mustModel(cur.Update(key('t')))
	}
	if cur.prefixIdx != 0 {
		t.Errorf("cycling the full list should wrap back to none, prefixIdx=%d", cur.prefixIdx)
	}
}

// VAL-BANNER-PREFIX-001: 't' works from a non-dashboard view and composes with the
// 'i' dotted wordmark without crashing.
func TestBannerPrefix_GlobalAndWithDotted(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 45
	m.view = viewCompare
	m.dottedI = true

	on := mustModel(m.Update(key('t')))
	if on.prefixIdx != 1 {
		t.Fatal("'t' should cycle from a non-dashboard view too")
	}
	frame := plain(on.headerView())
	if !strings.Contains(frame, bannerPrefixes[1]) {
		t.Errorf("prefixed+dotted banner should show the glyph, got:\n%s", frame)
	}
	if !strings.ContainsRune(frame, diaeresisMark) {
		t.Error("the ï diaeresis should still render alongside the prefix glyph")
	}
	t.Logf("prefixed dotted banner:\n%s", frame)
}
