package tui

import (
	"path"
	"strings"

	"charm.land/lipgloss/v2"
	figure "github.com/common-nighthawk/go-figure"
)

// DefaultBannerFont is the banner FIGlet font used when none is chosen (and the
// safe fallback for an unknown/removed font). "roman" is the default (#44) — the
// serif wordmark the curated 't' prefix glyphs are drawn to match.
const DefaultBannerFont = "roman"

// CuratedFonts is the curated cycle the live 'f' toggle walks — the user's
// favorites plus a couple of compact fallbacks. Every entry is a bundled
// go-figure font, so cycling can never land on an invalid one.
var CuratedFonts = []string{"roman", "alligator2", "slant", "standard", "small"}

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

// diaeresisMark is a fallback dot used only when a glyph has no detectable ink
// (defensive). The real diaeresis is drawn with the FONT'S OWN densest stroke
// glyph so it matches the wordmark's weight (see overlayDiaeresis).
const diaeresisMark = '█'

// overlayDiaeresis returns the "i" block with a diaeresis added ON TOP, drawn at
// the FONT'S scale and weight so "Tokenomïcs" reads as one cohesive FIGlet wordmark
// with a native ï — not two tiny tacked-on dots. It (1) locates the i's stem by
// column ink-frequency (robust across fonts, ignoring serif rows), (2) draws the
// two dots with the glyph's OWN densest stroke rune so they share the wordmark's
// ink, sized proportionally to the stem, and (3) uses two dot rows on tall fonts
// so the diaeresis carries the font's weight. It never passes a non-ASCII rune to
// go-figure. The added rows keep the block taller; callers pad the neighbouring
// blocks to match.
func overlayDiaeresis(lines []string) []string {
	h := len(lines)
	width := 0
	freq := make(map[int]int)
	ink := map[rune]int{}
	for _, ln := range lines {
		r := []rune(ln)
		if len(r) > width {
			width = len(r)
		}
		for i, c := range r {
			if c != ' ' {
				freq[i]++
				ink[c]++
			}
		}
	}
	if h == 0 || width < 1 {
		return lines
	}
	// Stem = the columns inked in the most rows (persist through the glyph),
	// ignoring the wide serif rows that only appear once or twice.
	maxFreq := 0
	for _, f := range freq {
		if f > maxFreq {
			maxFreq = f
		}
	}
	minS, maxS := -1, -1
	for c := 0; c < width; c++ {
		if maxFreq > 0 && freq[c] >= maxFreq {
			if minS < 0 {
				minS = c
			}
			maxS = c
		}
	}
	if minS < 0 {
		minS, maxS = 0, width-1
	}
	center := (minS + maxS) / 2
	stemW := maxS - minS + 1

	// Draw with the glyph's own densest stroke rune → same ink/weight as the font.
	mark := diaeresisMark
	best := 0
	for r, cnt := range ink {
		if cnt > best {
			best, mark = cnt, r
		}
	}

	// Dot geometry scaled to the stem: two dots straddling the centre with a gap.
	dotW := stemW / 3
	if dotW < 1 {
		dotW = 1
	}
	if dotW > 3 {
		dotW = 3
	}
	gap := dotW
	span := 2*dotW + gap
	start := center - span/2
	rows := 1
	if h >= 6 { // tall fonts carry a two-row diaeresis at the wordmark's weight
		rows = 2
	}
	mkRow := func() string {
		row := make([]rune, width)
		for i := range row {
			row[i] = ' '
		}
		fill := func(s int) {
			for c := s; c < s+dotW; c++ {
				if c >= 0 && c < width {
					row[c] = mark
				}
			}
		}
		fill(start)              // left dot
		fill(start + dotW + gap) // right dot
		return string(row)
	}
	out := make([]string, 0, h+rows)
	for i := 0; i < rows; i++ {
		out = append(out, mkRow())
	}
	return append(out, lines...)
}

// bannerDottedTextFont composes the "Tokenomïcs" wordmark best-effort: it renders
// the ASCII pieces "Tokenom", "i", and "cs" through go-figure, overlays a native
// diaeresis on the "i" block (at the font's scale), pads the neighbours to the
// same height, and joins them horizontally. It never feeds a non-ASCII rune to
// go-figure, so it can never crash — the whole point being to let the user SEE the
// ï in the banner as part of the font.
func bannerDottedTextFont(font string) string {
	font = ResolveFont(font)
	left := figletLines("Tokenom", font)
	iLines := figletLines("i", font)
	mid := overlayDiaeresis(iLines)
	right := figletLines("cs", font)
	// The diaeresis added one or two rows on top of "i"; give the neighbours the
	// same number of blank top rows so JoinHorizontal(Top) keeps the letters aligned.
	for pad := len(mid) - len(iLines); pad > 0; pad-- {
		left = append([]string{""}, left...)
		right = append([]string{""}, right...)
	}
	return lipgloss.JoinHorizontal(lipgloss.Top,
		strings.Join(left, "\n"), strings.Join(mid, "\n"), strings.Join(right, "\n"))
}

// BannerWithFontDotted renders the diaeresis "Tokenomïcs" variant in the given
// font with the same teal→violet gradient as BannerWithFont. Rendering is
// best-effort and crash-free (see bannerDottedTextFont).
func BannerWithFontDotted(font string) string {
	return gradientText(bannerDottedTextFont(font), gradFrom, gradTo)
}

// The decorative 't' prefix glyphs are rendered as BIG multi-line block art at the
// banner's height and stitched under a single gradient with the wordmark — see
// banner_art.go (bannerPrefixArts / bannerComposePlain / BannerFull).
