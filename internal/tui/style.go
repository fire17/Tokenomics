package tui

import (
	"fmt"
	"image/color"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
)

// Palette. Colors are expressed as truecolor hex; lipgloss downsamples to the
// terminal's real profile at render time. The banner gradient interpolates
// between gradFrom and gradTo.
var (
	gradFrom = lipgloss.Color("#00E5C4") // teal
	gradTo   = lipgloss.Color("#7C5CFF") // violet

	colHeader = lipgloss.Color("#7C5CFF")
	colAccent = lipgloss.Color("#00E5C4")
	colDim    = lipgloss.Color("#8A8FA3")
	colOK     = lipgloss.Color("#3FD07A")
	colWarn   = lipgloss.Color("#E7B85B")
	colHot    = lipgloss.Color("#E5484D") // red — the expensive end of the cost heat ramp
	colBorder = lipgloss.Color("#3A3F52")

	// colProjection is the distinct hue for the "Projection" panel and the menu
	// selection marker, so a selected/projected state reads apart from the
	// detection-green (active) and dim (absent) states.
	colProjection = lipgloss.Color("#FF7AB6") // magenta/pink
)

// projPalette is the per-recommendation color ring the Projection panel uses to
// color-match each selected rec's name to its factor in the compounding formula
// (e.g. "×2.0 × ×3.36 = ×6.7" with each factor in its rec's color). Colors are
// visually distinct; projFactorColor cycles them for any number of selections.
var projPalette = []color.Color{
	lipgloss.Color("#00E5C4"), // teal
	lipgloss.Color("#FF7AB6"), // pink
	lipgloss.Color("#E7B85B"), // amber
	lipgloss.Color("#7C5CFF"), // violet
	lipgloss.Color("#3FD07A"), // green
	lipgloss.Color("#5AB0FF"), // blue
}

func projFactorColor(i int) color.Color { return projPalette[i%len(projPalette)] }

func projFactorStyle(i int) lipgloss.Style {
	return lipgloss.NewStyle().Bold(true).Foreground(projFactorColor(i))
}

var (
	// projTitleStyle / projSelStyle / projBoxStyle style the Projection panel and
	// the menu multi-select marker in the distinct projection hue.
	projTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(colProjection)
	projSelStyle   = lipgloss.NewStyle().Bold(true).Foreground(colProjection)
	projBoxStyle   = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colProjection).
			Padding(0, 1)
)

// heatStyle maps a per-row share of total cost to a green→amber→red heat color so
// the biggest spend pops in the usage panel. It degrades cleanly on no-color
// terminals (lipgloss downsamples, and stripping ANSI recovers the plain number).
func heatStyle(share float64) lipgloss.Style {
	switch {
	case share >= 0.5:
		return lipgloss.NewStyle().Foreground(colHot) // dominant spend
	case share >= 0.2:
		return lipgloss.NewStyle().Foreground(colWarn) // sizable
	default:
		return lipgloss.NewStyle().Foreground(colOK) // cheap
	}
}

var (
	subtitleStyle = lipgloss.NewStyle().Foreground(colDim).Italic(true)
	headerStyle   = lipgloss.NewStyle().Bold(true).Foreground(colHeader)
	labelStyle    = lipgloss.NewStyle().Foreground(colDim)
	valueStyle    = lipgloss.NewStyle().Foreground(lipgloss.Color("#E6E8F0"))
	accentStyle   = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	okStyle       = lipgloss.NewStyle().Foreground(colOK)
	warnStyle     = lipgloss.NewStyle().Foreground(colWarn)
	dimStyle      = lipgloss.NewStyle().Foreground(colDim)
	footerStyle   = lipgloss.NewStyle().Foreground(colDim)

	panelTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	panelBoxStyle   = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colBorder).
			Padding(0, 1)

	// 3-STATE recommendation status DOT (recstate #11 R1). The single glyph +
	// color conveys a rec's live state in the menu, replacing the old [ ]/[x]
	// checkbox: dotGreenStyle ● = ACTIVE (present & effectively active), dotWhiteStyle
	// ● = AVAILABLE but NOT active (present, user-deactivated), dotDimStyle ○ = NOT
	// AVAILABLE (not detected present).
	dotGreenStyle = lipgloss.NewStyle().Foreground(colOK)
	dotWhiteStyle = lipgloss.NewStyle().Foreground(lipgloss.Color("#E6E8F0"))
	dotDimStyle   = lipgloss.NewStyle().Foreground(colDim)
)

// panel wraps a titled body in a rounded border box.
func panel(title, body string) string {
	inner := lipgloss.JoinVertical(lipgloss.Left, panelTitleStyle.Render(title), body)
	return panelBoxStyle.Render(inner)
}

// ---- #52 signed BAND-WIDTH: static cyan→purple spread-about-midpoint ----

// colorRGB extracts a color.Color's 8-bit-per-channel RGB components in [0,255]
// (RGBA returns 16-bit values, so >>8 recovers the byte).
func colorRGB(c color.Color) (r, g, b float64) {
	cr, cg, cb, _ := c.RGBA()
	return float64(cr >> 8), float64(cg >> 8), float64(cb >> 8)
}

// clampChannel rounds and clamps a color component to a valid [0,255] byte.
func clampChannel(v float64) uint8 {
	v = math.Round(v)
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// rgbHex formats an RGB triple as a lowercase "#rrggbb" color.
func rgbHex(r, g, b float64) color.Color {
	return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", clampChannel(r), clampChannel(g), clampChannel(b)))
}

// spreadEndpoints spreads the static banner's two endpoint hues (gradFrom, gradTo)
// about their RGB midpoint by scale s = 1 + f, where f is the signed band-width
// offset (#52). f=0 (s=1) is a HARD IDENTITY — the literal gradFrom/gradTo are
// returned so the offset-0 static banner is byte-for-byte identical to today. f<0
// (s<1) pulls the endpoints toward the midpoint (hues CLOSER; s=0 collapses to a
// single mid hue); f>0 (s>1) pushes them apart (spanning more of the spectrum;
// channels clamp at the gamut edges).
func spreadEndpoints(f float64) (from, to color.Color) {
	if f == 0 {
		return gradFrom, gradTo // guaranteed pixel-identical to today
	}
	fr, fg, fb := colorRGB(gradFrom)
	tr, tg, tb := colorRGB(gradTo)
	mr, mg, mb := (fr+tr)/2, (fg+tg)/2, (fb+tb)/2
	s := 1 + f
	from = rgbHex(mr+(fr-mr)*s, mg+(fg-mg)*s, mb+(fb-mb)*s)
	to = rgbHex(mr+(tr-mr)*s, mg+(tg-mg)*s, mb+(tb-mb)*s)
	return from, to
}

// ---- #9 banner HUE-SHIFT: rotate every banner color around the wheel ----

// rgbToHSV converts an RGB triple (each channel in [0,255]) to HSV, with h in
// degrees [0,360) and s,v in [0,1]. It is the inverse of hsvToRGB and backs the
// hue-shift rotation (#9): rotate the H, keep S and V.
func rgbToHSV(r, g, b float64) (h, s, v float64) {
	r, g, b = r/255, g/255, b/255
	mx := math.Max(r, math.Max(g, b))
	mn := math.Min(r, math.Min(g, b))
	v = mx
	d := mx - mn
	if mx > 0 {
		s = d / mx
	}
	if d == 0 {
		return 0, s, v // achromatic (gray): hue is undefined → 0
	}
	switch mx {
	case r:
		h = math.Mod((g-b)/d, 6)
	case g:
		h = (b-r)/d + 2
	default:
		h = (r-g)/d + 4
	}
	h *= 60
	if h < 0 {
		h += 360
	}
	return h, s, v
}

// hsvToRGB converts an HSV color (h in degrees, s and v in [0,1]) to RGB in
// [0,255]. It mirrors gradient.hsv (kept TUI-local so this presentation concern
// never reaches into the core engine package).
func hsvToRGB(h, s, v float64) (r, g, b float64) {
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	c := v * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	mLo := v - c
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return (r + mLo) * 255, (g + mLo) * 255, (b + mLo) * 255
}

// rotatedRGB rotates an RGB triple's HUE by deg degrees (mod 360), preserving
// saturation and value, and returns the rotated RGB (each channel in [0,255]).
func rotatedRGB(r, g, b, deg float64) (float64, float64, float64) {
	h, s, v := rgbToHSV(r, g, b)
	h = math.Mod(h+deg, 360)
	if h < 0 {
		h += 360
	}
	return hsvToRGB(h, s, v)
}

// rotateHue rotates a color's HUE around the wheel by deg degrees, preserving its
// saturation and value (#9 banner hue-shift). deg==0 is a HARD IDENTITY — the input
// color is returned UNCHANGED so the hue-shift default is pixel-identical to today.
func rotateHue(c color.Color, deg float64) color.Color {
	if deg == 0 {
		return c // guaranteed pixel-identical to today
	}
	r, g, b := colorRGB(c)
	nr, ng, nb := rotatedRGB(r, g, b, deg)
	return rgbHex(nr, ng, nb)
}

// rotateHueHex rotates a single "#rrggbb" ramp entry's hue by deg degrees and
// returns the rotated hex string (the form gradientTextRamp consumes).
func rotateHueHex(hexc string, deg float64) string {
	r, g, b := colorRGB(lipgloss.Color(hexc))
	nr, ng, nb := rotatedRGB(r, g, b, deg)
	return fmt.Sprintf("#%02x%02x%02x", clampChannel(nr), clampChannel(ng), clampChannel(nb))
}

// rotateRamp rotates every color in a precomputed hex ramp by deg degrees (#9).
// deg==0 is a HARD IDENTITY — the SAME slice is returned unchanged, so a dynamic /
// animated banner at 0° is byte-for-byte identical to today.
func rotateRamp(r []string, deg float64) []string {
	if deg == 0 {
		return r // guaranteed pixel-identical to today
	}
	out := make([]string, len(r))
	for i, c := range r {
		out[i] = rotateHueHex(c, deg)
	}
	return out
}

// gradientText applies a horizontal (left→right) gradient across every glyph of
// a possibly multi-line string, blending from→to by column position. It uses
// lipgloss.Blend1D for the color ramp and lipgloss styling per glyph, so the
// result carries real ANSI color codes (BANNER-001: colored/gradient).
func gradientText(s string, from, to color.Color) string {
	lines := strings.Split(s, "\n")
	width := 0
	for _, ln := range lines {
		if n := len([]rune(ln)); n > width {
			width = n
		}
	}
	if width == 0 {
		return s
	}
	ramp := lipgloss.Blend1D(width, from, to)
	var out []string
	for _, ln := range lines {
		var b []byte
		col := 0
		for _, r := range ln {
			idx := col
			if idx >= len(ramp) {
				idx = len(ramp) - 1
			}
			b = append(b, []byte(lipgloss.NewStyle().Foreground(ramp[idx]).Render(string(r)))...)
			col++
		}
		out = append(out, string(b))
	}
	return strings.Join(out, "\n")
}

// gradientTextRamp is gradientText with an explicit, precomputed per-column color
// ramp (hex strings) instead of a two-color blend — so a caller can drive the
// horizontal sweep from any source (e.g. the score-reactive rainbow from
// internal/core/gradient). Column c of every line is painted ramp[c] (clamped to
// the last entry for lines longer than the ramp). An empty ramp returns s unpainted.
func gradientTextRamp(s string, ramp []string) string {
	if len(ramp) == 0 {
		return s
	}
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, ln := range lines {
		var b []byte
		col := 0
		for _, r := range ln {
			idx := col
			if idx >= len(ramp) {
				idx = len(ramp) - 1
			}
			b = append(b, []byte(lipgloss.NewStyle().Foreground(lipgloss.Color(ramp[idx])).Render(string(r)))...)
			col++
		}
		out = append(out, string(b))
	}
	return strings.Join(out, "\n")
}
