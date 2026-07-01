package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/gradient"
)

// This file composes the decorated banner: it stitches the 't' prefix glyph art
// (from banner_glyphs.go) to the LEFT of the FIGlet wordmark at the same height and
// sweeps the whole thing under ONE gradient, so prefix + wordmark read as a single
// cohesive banner. The glyph art itself lives in banner_glyphs.go (the user's exact
// glyph set, drawn in the roman font's own weight/serif).

// blockOfSpaces is an h×w block of spaces used as the seam gap between the prefix
// art and the wordmark.
func blockOfSpaces(h, w int) string {
	row := strings.Repeat(" ", w)
	rows := make([]string, h)
	for i := range rows {
		rows[i] = row
	}
	return strings.Join(rows, "\n")
}

// bannerComposePlain builds the PLAIN (uncolored) decorated banner block: the
// wordmark ("Tokenomics", or the dotted "Tokenomïcs") with the optional big prefix
// glyph art stitched to its left at the same height. The caller applies ONE gradient
// over the whole thing, so prefix + wordmark read as a single cohesive gradient
// banner (no seam, matching scale/color).
func bannerComposePlain(font string, dotted bool, prefixIdx int) string {
	word := bannerTextFont(font)
	if dotted {
		word = bannerDottedTextFont(font)
	}
	art := bannerPrefixArtForFont(font, prefixIdx, lipgloss.Height(word))
	if len(art) == 0 {
		return word
	}
	gap := blockOfSpaces(lipgloss.Height(word), 2)
	return lipgloss.JoinHorizontal(lipgloss.Top, strings.Join(art, "\n"), gap, word)
}

// BannerFull renders the fully-decorated banner (optional big prefix art + the
// plain-or-dotted wordmark) in a single teal→violet gradient sweep — the seamless,
// cohesive banner the header shows.
func BannerFull(font string, dotted bool, prefixIdx int) string {
	return gradientText(bannerComposePlain(font, dotted, prefixIdx), gradFrom, gradTo)
}

// BannerFullRainbow is BannerFull swept by the SCORE-REACTIVE rainbow instead of
// the fixed teal→violet blend: the wordmark (+ optional prefix art) is painted with
// internal/core/gradient's log-normalized red→violet ramp, its right/top hue driven
// by the tokenomics multiplier (low mult → mostly red; higher → sweeps toward
// violet). The left edge is always the red baseline, so the banner visually "fills
// up" the spectrum as the multiplier climbs. It composes with the font / ï / prefix
// toggles exactly like BannerFull (same plain composition, different coloring).
func BannerFullRainbow(font string, dotted bool, prefixIdx int, mult float64) string {
	plain := bannerComposePlain(font, dotted, prefixIdx)
	// Width = the widest line in RUNES (FIGlet art is ASCII, so runes == cells), which
	// is the column count gradientTextRamp indexes into.
	width := 0
	for _, ln := range strings.Split(plain, "\n") {
		if n := len([]rune(ln)); n > width {
			width = n
		}
	}
	if width < 1 {
		return plain
	}
	return gradientTextRamp(plain, gradient.Ramp(mult, gradient.DefaultMmax, width))
}
