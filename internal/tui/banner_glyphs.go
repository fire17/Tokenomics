package tui

import "strings"

// This file holds the 't' prefix glyphs as hand-crafted BIG art drawn in the ROMAN
// banner font's own idiom — its rounded/serif "ink" (o 8 d b P Y . ' `) rather than
// solid unicode blocks — so a cycled glyph reads as if it belongs to the roman
// "Tokenomics" wordmark. Index 0 is "none"; the list is the user's EXACT set and
// order (so cycling matches), and each entry keeps the real unicode glyph as its
// compact footer legend. Art is authored at roman's 7-row height and fit to the
// active font's height by bannerPrefixArtLines. (Roman is the trial font; other
// fonts reuse this roman-style art for now.)

// bannerPrefix is one 't' prefix: the real unicode glyph (footer legend + identity)
// and its big roman-style art (nil for the "none" state).
type bannerPrefix struct {
	glyph string
	art   []string
}

// art builds an art block from per-line strings, right-padding every line to the
// widest so the block is a clean rectangle that stitches flush against the wordmark.
// (Double-quoted lines let the roman-style serif backtick appear in the art.)
func art(lines ...string) []string {
	w := 0
	for _, ln := range lines {
		if n := len([]rune(ln)); n > w {
			w = n
		}
	}
	for i, ln := range lines {
		if pad := w - len([]rune(ln)); pad > 0 {
			lines[i] = ln + strings.Repeat(" ", pad)
		}
	}
	return lines
}

// bannerPrefixes is the user's EXACT glyph cycle (index 0 = none, wraps). Each art
// is drawn in roman's weight/serif; ornate glyphs (⛬ ❂ ⚡ ⌬ …) are evoked as best
// the ASCII idiom allows.
var bannerPrefixes = []bannerPrefix{
	{"", nil},

	// ◬ — up-triangle with a bar through it.
	{"◬", art(
		"     d.",
		"    d88b",
		"   dP==Yb",
		"  d888888b",
		" d88888888b",
		"d8888888888b",
		"`Y8888888888P'",
	)},

	// ▲ — filled up-triangle.
	{"▲", art(
		"     d.",
		"    d88b",
		"   d8888b",
		"  d888888b",
		" d88888888b",
		"d8888888888b",
		"`Y8888888888P'",
	)},

	// ▴ — small up-triangle (centred).
	{"▴", art(
		"",
		"",
		"    d.",
		"   d88b",
		"  d8888b",
		"  `Y88P'",
		"",
	)},

	// △ — hollow up-triangle.
	{"△", art(
		"     d.",
		"    d' b",
		"   dP  Yb",
		"  d'    b",
		" dP      Yb",
		"d'        b",
		"`Yoooooooood'",
	)},

	// ⛬ — ornate diamond within a frame.
	{"⛬", art(
		" .oo\"oo.",
		"o'  d.  'o",
		"8  d88b  8",
		"8 d8||8b 8",
		"8  Y88P  8",
		"o.  YP  .o",
		" 'oooooo'",
	)},

	// ⸫ — one dot over two (dotted triangular colon).
	{"⸫", art(
		"",
		"     o8o",
		"     Y8P",
		"",
		" o8o    o8o",
		" Y8P    Y8P",
		"",
	)},

	// ⁘ — four dots (two over two).
	{"⁘", art(
		"",
		" o8o   o8o",
		" Y8P   Y8P",
		"",
		" o8o   o8o",
		" Y8P   Y8P",
		"",
	)},

	// ✜ — heavy open-centre cross.
	{"✜", art(
		"     d88b",
		"     8||8",
		" d888P  Y888b",
		" 8|        |8",
		" Y888b  d888P",
		"     8||8",
		"     Y88P",
	)},

	// ❖ — diamond with an inset X.
	{"❖", art(
		"      d.",
		"     dYbP",
		"    d8XX8b",
		"   dPX88XPb",
		"    Y8XX8P",
		"     YbdP",
		"      YP",
	)},

	// ◆ — filled diamond.
	{"◆", art(
		"     d.",
		"    d88b",
		"   d8888b",
		"  d888888b",
		"   Y8888P",
		"    Y88P",
		"     YP",
	)},

	// ⬢ — hexagon (outline).
	{"⬢", art(
		"   d\"\"b",
		"  dP  Yb",
		" d8    8b",
		" 8      8",
		" Y8    8P",
		"  Yb  dP",
		"   Yood'",
	)},

	// ✦ — four-pointed star.
	{"✦", art(
		"     d.",
		"     88",
		"  o..88..o",
		"  Yb    dP",
		"  o'    'o",
		"     88",
		"     Y'",
	)},

	// ❂ — eight-pointed star in a circle.
	{"❂", art(
		" .o\"|\"o.",
		"o' \\8/ 'o",
		"8 --88-- 8",
		"8  d88b  8",
		"o. /Y8\\ .o",
		" 'o.|.o'",
		"   \"\"\"",
	)},

	// ⧫ — black lozenge (narrow diamond).
	{"⧫", art(
		"    d.",
		"   d88b",
		"   8888",
		"   8888",
		"   Y88P",
		"    YP",
		"    '",
	)},

	// ⚡ — lightning bolt.
	{"⚡", art(
		"     d8P",
		"    d8P",
		"   d88888",
		"      d8P",
		"     d8P",
		"    d8P",
		"   dP",
	)},

	// ◉ — fisheye (ring with a filled centre).
	{"◉", art(
		"  .oooo.",
		" dP    Yb",
		"o'  d8  'o",
		"8  d88b  8",
		"o.  Y8  .o",
		" Yb    dP",
		"  'oooo'",
	)},

	// ⌬ — benzene ring (hexagon with an inner ring).
	{"⌬", art(
		"   d\"\"b",
		"  dP.ooYb",
		" d8P  Yb8b",
		" 8 8  8 8",
		" Y8b  dP8P",
		"  Yb'oodP",
		"   Yood'",
	)},
}

// bannerPrefixLabel is the compact real glyph for prefix index i (footer legend),
// or "" for none/out-of-range.
func bannerPrefixLabel(i int) string {
	if i <= 0 || i >= len(bannerPrefixes) {
		return ""
	}
	return bannerPrefixes[i].glyph
}

// bannerPrefixArtLines returns the big art for prefix index i fit to height, or nil
// for the none/out-of-range state.
func bannerPrefixArtLines(i, height int) []string {
	if i <= 0 || i >= len(bannerPrefixes) || len(bannerPrefixes[i].art) == 0 {
		return nil
	}
	return fitLines(bannerPrefixes[i].art, height)
}

// fitLines resizes art to exactly h rows: taller banners pad the art with blank rows
// top and bottom (vertically centred); shorter banners crop to the centre h rows.
// The art's own width is preserved so it stays a clean rectangle.
func fitLines(artLines []string, h int) []string {
	if h < 1 {
		h = 1
	}
	if len(artLines) == h {
		return artLines
	}
	w := 0
	for _, ln := range artLines {
		if n := len([]rune(ln)); n > w {
			w = n
		}
	}
	blank := strings.Repeat(" ", w)
	if len(artLines) < h {
		out := make([]string, 0, h)
		top := (h - len(artLines)) / 2
		for i := 0; i < top; i++ {
			out = append(out, blank)
		}
		out = append(out, artLines...)
		for len(out) < h {
			out = append(out, blank)
		}
		return out
	}
	start := (len(artLines) - h) / 2
	return artLines[start : start+h]
}
