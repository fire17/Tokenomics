package tui

import (
	"path"
	"strings"

	"charm.land/lipgloss/v2"
	figure "github.com/common-nighthawk/go-figure"
)

// DefaultBannerFont is the banner FIGlet font used when none is chosen (and the
// safe fallback for an unknown/removed font). "alligator2" is the user's default
// favorite.
const DefaultBannerFont = "alligator2"

// CuratedFonts is the curated cycle the live 'f' toggle walks — the user's
// favorites plus a couple of compact fallbacks. Every entry is a bundled
// go-figure font, so cycling can never land on an invalid one.
var CuratedFonts = []string{"alligator2", "roman", "slant", "standard", "small"}

// FontAvailable reports whether name is a bundled go-figure font. It asks the
// embedded asset table (never touching disk) and treats any lookup error as
// "unavailable", so it is a safe pre-check that keeps us from ever calling
// go-figure with a name that would panic.
func FontAvailable(name string) bool {
	if name == "" {
		return false
	}
	_, err := figure.Asset(path.Join("fonts", name+".flf"))
	return err == nil
}

// ResolveFont returns name when it is a bundled font, else the safe default. It
// is the single validation seam every render path routes through so an unknown
// --font / profile value degrades gracefully and never crashes (go-figure would
// otherwise panic on an unknown font).
func ResolveFont(name string) string {
	if FontAvailable(name) {
		return name
	}
	return DefaultBannerFont
}

// nextFont returns the font after cur in the curated cycle, wrapping around. An
// unrecognized current font restarts the cycle at its first entry.
func nextFont(cur string) string {
	for i, f := range CuratedFonts {
		if f == cur {
			return CuratedFonts[(i+1)%len(CuratedFonts)]
		}
	}
	return CuratedFonts[0]
}

// bannerTextFont is the raw FIGlet-style ASCII lettering for "Tokenomics" in the
// given font (no color). font is validated first, so an unknown name renders the
// default rather than panicking. It is deterministic and TTY-independent.
func bannerTextFont(font string) string {
	font = ResolveFont(font)
	return strings.TrimRight(figure.NewFigure("Tokenomics", font, true).String(), "\n")
}

// bannerText is the default-font raw lettering (kept for tests and the plain
// Banner()).
func bannerText() string { return bannerTextFont(DefaultBannerFont) }

// BannerWithFont renders the "Tokenomics" FIGlet banner in the given font with
// the horizontal teal→violet gradient (BANNER-001). The gradient is applied per
// glyph so the output carries real ANSI color codes.
func BannerWithFont(font string) string {
	return gradientText(bannerTextFont(font), gradFrom, gradTo)
}

// Banner renders the banner in the default font.
func Banner() string { return BannerWithFont(DefaultBannerFont) }

// BannerWordAlt is the diaeresis variant of the wordmark the 'i' key toggles to:
// "Tokenomïcs" with ï = U+00EF. It is documentation of intent only — it is NEVER
// fed to go-figure, which log.Fatals on any non-ASCII rune. The big-letter dotted
// form is composed safely by bannerDottedTextFont instead.
const BannerWordAlt = "Tokenomïcs"

// figletLines renders ASCII text in font via go-figure and returns its lines. The
// caller MUST pass ASCII: go-figure calls log.Fatal (killing the process) on any
// non-ASCII rune, so the dotted variant is composed from ASCII pieces here rather
// than handed the raw ï.
func figletLines(text, font string) []string {
	font = ResolveFont(font)
	s := strings.TrimRight(figure.NewFigure(text, font, true).String(), "\n")
	return strings.Split(s, "\n")
}

// diaeresisMark is the dot placed (twice) above the "i" to render the ï best-effort
// in the big FIGlet lettering.
const diaeresisMark = '·' // ·

// overlayDiaeresis returns the "i" block with a diaeresis (two dots) added on a new
// top row, centered over the glyph — turning a plain FIGlet "i" into a dotted "ï"
// without ever passing a non-ASCII rune to go-figure. The added row keeps the
// block one line taller; callers pad the neighbouring blocks to match.
func overlayDiaeresis(lines []string) []string {
	width, minC, maxC := 0, 1<<30, -1
	for _, ln := range lines {
		r := []rune(ln)
		if len(r) > width {
			width = len(r)
		}
		for i, c := range r {
			if c != ' ' {
				if i < minC {
					minC = i
				}
				if i > maxC {
					maxC = i
				}
			}
		}
	}
	if maxC < 0 { // an all-blank block (defensive) — center on the whole width
		minC, maxC = 0, width-1
	}
	if width < 1 {
		width = 1
	}
	center := (minC + maxC) / 2
	dot := make([]rune, width)
	for i := range dot {
		dot[i] = ' '
	}
	place := func(col int) {
		if col >= 0 && col < width {
			dot[col] = diaeresisMark
		}
	}
	place(center - 1)
	place(center + 1)
	return append([]string{string(dot)}, lines...)
}

// bannerDottedTextFont composes the "Tokenomïcs" wordmark best-effort: it renders
// the ASCII pieces "Tokenom", "i", and "cs" through go-figure, overlays a diaeresis
// on the "i" block, pads the neighbours to the same height, and joins them
// horizontally. It never feeds a non-ASCII rune to go-figure, so it can never
// crash — the whole point being to let the user SEE the ï in the banner.
func bannerDottedTextFont(font string) string {
	font = ResolveFont(font)
	left := figletLines("Tokenom", font)
	mid := overlayDiaeresis(figletLines("i", font))
	right := figletLines("cs", font)
	// The diaeresis added a top row to mid; give left/right a matching blank top
	// row so JoinHorizontal(Top) keeps the letter rows aligned.
	left = append([]string{""}, left...)
	right = append([]string{""}, right...)
	return lipgloss.JoinHorizontal(lipgloss.Top,
		strings.Join(left, "\n"), strings.Join(mid, "\n"), strings.Join(right, "\n"))
}

// BannerWithFontDotted renders the diaeresis "Tokenomïcs" variant in the given
// font with the same teal→violet gradient as BannerWithFont. Rendering is
// best-effort and crash-free (see bannerDottedTextFont).
func BannerWithFontDotted(font string) string {
	return gradientText(bannerDottedTextFont(font), gradFrom, gradTo)
}

// bannerPrefixes is the cycle the 't' key walks for a decorative glyph placed to
// the LEFT of the banner. The first entry is "none". These are raw unicode glyphs
// rendered as an accent beside the FIGlet art — they are NEVER fed to go-figure
// (which is ASCII-only and log.Fatals on non-ASCII); withBannerPrefix composes
// them as a side accent instead, so they can never crash the banner.
var bannerPrefixes = []string{"", "◬", "▲", "▴", "△", "⛬", "⸫", "⁘", "✜", "❖", "◆", "⬢", "✦", "❂", "⧫", "⚡", "◉", "⌬"}

// bannerPrefixGlyph returns the prefix glyph at cycle index i (wrapping), or "" for
// the "none" state.
func bannerPrefixGlyph(i int) string {
	if len(bannerPrefixes) == 0 {
		return ""
	}
	return bannerPrefixes[((i % len(bannerPrefixes)) + len(bannerPrefixes)) % len(bannerPrefixes)]
}

// bannerPrefixStyle colors the decorative prefix glyph in the banner's gradient
// family (its leading teal), so the accent reads as part of the wordmark.
var bannerPrefixStyle = lipgloss.NewStyle().Bold(true).Foreground(gradFrom)

// withBannerPrefix places glyph as a decorative accent to the LEFT of an
// already-rendered (multi-line, gradient-colored) banner, vertically centered
// against it. An empty glyph returns the banner unchanged. The glyph is rendered
// raw (never through go-figure), so any unicode symbol is safe.
func withBannerPrefix(banner, glyph string) string {
	if glyph == "" {
		return banner
	}
	mark := bannerPrefixStyle.Render(glyph) + " "
	return lipgloss.JoinHorizontal(lipgloss.Center, mark, banner)
}
