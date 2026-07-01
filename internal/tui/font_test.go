package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// FEATURE B: font validation — bundled fonts are available; unknown/empty names
// are not, and ResolveFont degrades an unknown name to the safe default rather
// than letting go-figure panic.
func TestFont_AvailabilityAndFallback(t *testing.T) {
	for _, f := range CuratedFonts {
		if !FontAvailable(f) {
			t.Errorf("curated font %q should be a bundled go-figure font", f)
		}
		if ResolveFont(f) != f {
			t.Errorf("ResolveFont(%q) = %q, want it unchanged", f, ResolveFont(f))
		}
	}
	for _, bad := range []string{"", "definitely-not-a-font", "roman.flf", "../etc/passwd"} {
		if FontAvailable(bad) {
			t.Errorf("FontAvailable(%q) = true, want false", bad)
		}
		if got := ResolveFont(bad); got != DefaultBannerFont {
			t.Errorf("ResolveFont(%q) = %q, want safe fallback %q", bad, got, DefaultBannerFont)
		}
	}
	if DefaultBannerFont != "roman" {
		t.Errorf("DefaultBannerFont = %q, want roman (#44 default)", DefaultBannerFont)
	}
}

// FEATURE B: the curated cycle walks every font in order and wraps back around.
func TestFont_NextFontCycles(t *testing.T) {
	cur := CuratedFonts[0]
	for i := 1; i <= len(CuratedFonts); i++ {
		cur = nextFont(cur)
		want := CuratedFonts[i%len(CuratedFonts)]
		if cur != want {
			t.Errorf("step %d: nextFont = %q, want %q", i, cur, want)
		}
	}
	// After a full lap we are back at the start.
	if cur != CuratedFonts[0] {
		t.Errorf("cycle did not wrap: ended at %q, want %q", cur, CuratedFonts[0])
	}
	// An unknown current font restarts the cycle.
	if got := nextFont("bogus"); got != CuratedFonts[0] {
		t.Errorf("nextFont(unknown) = %q, want %q", got, CuratedFonts[0])
	}
}

// FEATURE B: rendering honors the chosen font — roman and alligator2 produce
// genuinely different lettering, and stripping color recovers that font's raw
// FIGlet art (roman uses distinctive 'o' runs; alligator2 uses ':' runs).
func TestFont_BannerRendersChosenFont(t *testing.T) {
	roman := plain(BannerWithFont("roman"))
	allig := plain(BannerWithFont("alligator2"))
	if roman == allig {
		t.Fatal("roman and alligator2 banners should differ")
	}
	if roman != bannerTextFont("roman") {
		t.Error("stripping color from the roman banner should recover its raw lettering")
	}
	if !strings.Contains(roman, "ooooooooooooo") {
		t.Errorf("roman banner missing its distinctive lettering:\n%s", roman)
	}
	if !strings.Contains(allig, ":::::::::::") {
		t.Errorf("alligator2 banner missing its distinctive lettering:\n%s", allig)
	}
	// An unknown font falls back to the default (roman) rather than crashing.
	if plain(BannerWithFont("no-such-font")) != roman {
		t.Error("unknown font should render the default banner, not panic or blank")
	}
}

// FEATURE B (TUI toggle): the 'f' key cycles the banner font live and persists
// the new choice through the injected saveFont callback.
func TestFont_KeyTogglesAndPersists(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	if m.bannerFont != DefaultBannerFont {
		t.Fatalf("initial font = %q, want default %q", m.bannerFont, DefaultBannerFont)
	}
	var saved string
	m.saveFont = func(name string) error { saved = name; return nil }
	m = sizeModel(m, 120, 40)

	next, cmd := m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
	m = next.(Model)
	if m.bannerFont != "alligator2" { // nextFont("roman") == "alligator2"
		t.Errorf("after 'f' font = %q, want alligator2", m.bannerFont)
	}
	// The header now renders the alligator2 banner live (its distinctive ':' runs).
	if !strings.Contains(plain(m.headerView()), ":::::::::::") {
		t.Error("header did not re-render in the newly selected alligator2 font")
	}
	// Running the returned command persists the choice. 'f' batches the persist
	// with a one-shot screen clear (banner height may change), so unwrap the batch.
	if cmd == nil {
		t.Fatal("'f' should return a persist command")
	}
	runCmd(cmd)
	if saved != "alligator2" {
		t.Errorf("saveFont got %q, want alligator2", saved)
	}

	// Cycling a full lap returns to the default font.
	for i := 0; i < len(CuratedFonts)-1; i++ {
		next, _ = m.Update(tea.KeyPressMsg{Code: 'f', Text: "f"})
		m = next.(Model)
	}
	if m.bannerFont != DefaultBannerFont {
		t.Errorf("after a full lap font = %q, want %q", m.bannerFont, DefaultBannerFont)
	}
}
