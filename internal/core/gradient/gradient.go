// Package gradient maps a tokenomics multiplier to a position on a
// red -> orange -> yellow -> green -> cyan -> blue -> violet rainbow and
// renders it as a hex color string.
//
// The mapping is LOG-normalized between 1x (the baseline, red end) and a
// theoretical maximum multiplier Mmax (the violet end): a multiplier climbing
// from 1x toward Mmax sweeps the full spectrum, but because the scale is
// logarithmic the early, easy gains near 1x move the hue quickly while the
// diminishing returns near Mmax move it slowly. This matches how token
// economics compounds.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and never a presentation/TUI package. A presentation layer (banner,
// TUI, etc.) imports this and applies the returned hex strings; this package
// itself knows nothing about lipgloss, terminals, or rendering.
package gradient

import (
	"fmt"
	"math"
	"strconv"
)

// DefaultMmax is the default theoretical maximum multiplier used for
// normalization. A multiplier of DefaultMmax maps to the violet end of the
// spectrum. It is deliberately a round "aspirational ceiling" (~1000x) rather
// than a value derived from any single user's usage.
const DefaultMmax = 1000.0

// rgb is an 8-bit-per-channel color used internally for interpolation.
type rgb struct {
	r, g, b float64
}

// stops are the seven rainbow anchor colors, in spectral order from the
// baseline end (red, t=0) to the top end (violet, t=1). Consecutive stops are
// linearly interpolated in RGB space to produce the continuous gradient.
var stops = []rgb{
	{255, 0, 0},   // red    (t = 0/6)
	{255, 127, 0}, // orange (t = 1/6)
	{255, 255, 0}, // yellow (t = 2/6)
	{0, 255, 0},   // green  (t = 3/6)
	{0, 255, 255}, // cyan   (t = 4/6)
	{0, 0, 255},   // blue   (t = 5/6)
	{139, 0, 255}, // violet (t = 6/6)
}

// Normalize maps a multiplier m (>= 1) to a normalized position t in [0, 1]
// using logarithmic normalization between 1x and mmax:
//
//	t = ln(m) / ln(mmax)
//
// The result is clamped to [0, 1], so m <= 1 yields 0 (red end) and m >= mmax
// yields 1 (violet end). It is safe against degenerate inputs: a non-positive
// or NaN m is treated as the baseline, and an mmax <= 1 collapses the scale so
// any m > 1 maps to the top.
func Normalize(m, mmax float64) float64 {
	if math.IsNaN(m) || m <= 1 {
		return 0
	}
	denom := math.Log(mmax)
	if denom <= 0 {
		// Degenerate ceiling (mmax <= 1): any m > 1 is already at/above it.
		return 1
	}
	return clamp01(math.Log(m) / denom)
}

// ColorForT returns the hex color (e.g. "#ff0000") at normalized position t
// along the rainbow, where t=0 is red and t=1 is violet. t is clamped to
// [0, 1].
func ColorForT(t float64) string {
	t = clamp01(t)
	// Scale t across the (len(stops)-1) segments between anchor colors.
	segCount := float64(len(stops) - 1)
	scaled := t * segCount
	i := int(math.Floor(scaled))
	if i >= len(stops)-1 {
		// t == 1 (or rounding above): pin to the final anchor.
		i = len(stops) - 2
	}
	local := scaled - float64(i)
	a, b := stops[i], stops[i+1]
	return hex(
		lerp(a.r, b.r, local),
		lerp(a.g, b.g, local),
		lerp(a.b, b.b, local),
	)
}

// ColorAt returns the hex color for multiplier m using an explicit theoretical
// maximum mmax. m=1 yields the red end and m=mmax yields the violet end.
func ColorAt(m, mmax float64) string {
	return ColorForT(Normalize(m, mmax))
}

// Color returns the hex color for multiplier m using DefaultMmax. It is the
// convenience entry point for callers that accept the default ~1000x ceiling.
func Color(m float64) string {
	return ColorAt(m, DefaultMmax)
}

// Ramp returns n hex colors forming a left -> right gradient sweep for a banner
// of width n at multiplier m, normalized against mmax. The left edge is always
// the red baseline and the right edge is the color at m, so the banner visually
// "fills up" the rainbow as the multiplier climbs: at m<=1 the whole banner is
// red, and at m>=mmax it sweeps the full red -> violet spectrum.
//
// n <= 0 returns an empty (non-nil) slice; n == 1 returns a single element
// equal to Color-at-m (the right/top end of the sweep).
func Ramp(m, mmax float64, n int) []string {
	out := make([]string, 0, max(n, 0))
	if n <= 0 {
		return out
	}
	top := Normalize(m, mmax)
	if n == 1 {
		return append(out, ColorForT(top))
	}
	for i := 0; i < n; i++ {
		frac := float64(i) / float64(n-1) // 0 at left edge, 1 at right edge
		out = append(out, ColorForT(top*frac))
	}
	return out
}

// NarrowBandWidth is the width, on the 0..1 rainbow axis, of the dynamic banner's
// score band: ~1/6 of the spectrum (≈ one segment / two adjacent hue stops). The
// band's POSITION slides with the multiplier while its width stays this narrow, so
// the banner shows a small hue slice (e.g. cyan→blue) rather than the whole
// red→violet sweep that Ramp produces.
const NarrowBandWidth = 1.0 / 6.0

// NarrowBand returns n hex colors forming a NARROW score-band gradient for
// multiplier m: a ~two-adjacent-hue slice of the rainbow whose POSITION slides with
// the log-normalized multiplier — very low → red→orange, low → orange→yellow, mid →
// yellow→green, high → green→cyan, higher → cyan→blue, highest → blue→violet. Unlike
// Ramp (which always starts at red and sweeps up to m's hue), the band is a fixed
// NarrowBandWidth-wide window centered on m's hue, clamped to stay within [0,1] at
// the spectrum ends. n <= 0 → empty; n == 1 → the single center hue.
func NarrowBand(m, mmax float64, n int) []string {
	return NarrowBandW(m, mmax, n, NarrowBandWidth)
}

// NarrowBandW is NarrowBand with an explicit band WIDTH on the 0..1 rainbow axis
// (settings #52: the gradient BAND-WIDTH knob). A smaller width samples a tinier
// arc of the spectrum, so adjacent banner cells land on nearly the same hue
// (colors CLOSER together); a larger width spans more of the red→violet axis, so
// the hues spread FARTHER apart. The center = Normalize(m, mmax) and the end
// clamping (keeping lo,hi within [0,1] at the spectrum extremes) are identical to
// NarrowBand — only the window's width is parameterized. A non-positive width
// falls back to NarrowBandWidth; the width is clamped to (0,1]. n <= 0 → empty;
// n == 1 → the single center hue.
func NarrowBandW(m, mmax float64, n int, width float64) []string {
	out := make([]string, 0, max(n, 0))
	if n <= 0 {
		return out
	}
	if width <= 0 {
		width = NarrowBandWidth
	}
	if width > 1 {
		width = 1
	}
	center := Normalize(m, mmax)
	if n == 1 {
		return append(out, ColorForT(center))
	}
	lo, hi := center-width/2, center+width/2
	switch {
	case lo < 0:
		lo, hi = 0, width
	case hi > 1:
		lo, hi = 1-width, 1
	}
	for i := 0; i < n; i++ {
		t := lo + (hi-lo)*float64(i)/float64(n-1)
		out = append(out, ColorForT(t))
	}
	return out
}

// offsetBase is the log base of the signed-offset ↔ band-width mapping. Base 6 is
// chosen so a signed offset f=+1 lands exactly at the full spectrum (width 1.0) and
// f=0 lands exactly at NarrowBandWidth (1/6): width = base^(f-1) with base=6 gives
// 6^(-1)=1/6 at f=0 and 6^0=1 at f=+1.
const offsetBase = 6.0

// WidthForOffset maps a signed CENTERED offset f∈[-1,+1] to an absolute band width
// on the 0..1 rainbow axis, log-symmetric about the default: f=0 → NarrowBandWidth
// (1/6) EXACTLY (special-cased so the identity is byte-exact, not float-approximate),
// f=+1 → 1.0 (full spectrum, colors farthest apart), f=-1 → 1/36 (narrowest, colors
// nearly identical). The result is always clamped to (0,1]. This is the invertible
// core of settings #52's signed band-width reframing (VAL-ARCH-001: pure, TUI-free).
func WidthForOffset(f float64) float64 {
	if f == 0 {
		return NarrowBandWidth // exact identity at the default/center
	}
	w := math.Pow(offsetBase, f-1)
	if w <= 0 {
		return NarrowBandWidth
	}
	if w > 1 {
		w = 1
	}
	return w
}

// OffsetForWidth is the exact inverse of WidthForOffset: it derives the signed
// CENTERED offset f∈[-1,+1] from an absolute band width w. w == NarrowBandWidth
// (1/6) → f=0 EXACTLY (special-cased for a byte-exact round trip at the default), so
// a zero-value / reset Model reads as +0%. Old persisted widths map cleanly onto the
// signed scale (e.g. 0.6 → ≈+0.72, 0.03 → ≈-0.96), clamped to [-1,+1].
func OffsetForWidth(w float64) float64 {
	if w == NarrowBandWidth {
		return 0 // exact identity at the default/center
	}
	if w <= 0 {
		return 0
	}
	f := 1 + math.Log(w)/math.Log(offsetBase)
	if f < -1 {
		return -1
	}
	if f > 1 {
		return 1
	}
	return f
}

// hsv converts an HSV color (h in degrees, s and v in [0,1]) to RGB in [0,255]. It
// backs the periodic hue wheel used by the seamless-loop banner animations.
func hsv(h, s, v float64) (r, g, b float64) {
	h = math.Mod(h, 360)
	if h < 0 {
		h += 360
	}
	c := v * s
	x := c * (1 - math.Abs(math.Mod(h/60, 2)-1))
	m := v - c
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
	return (r + m) * 255, (g + m) * 255, (b + m) * 255
}

// HueColor returns the fully-saturated rainbow color at hue position h, WRAPPED to
// [0,1) — so h and h+1 are identical. This periodicity is what lets the banner's
// scroll / hue-cycle animations loop seamlessly (unlike ColorForT, whose red end and
// violet end don't meet).
func HueColor(h float64) string {
	h = h - math.Floor(h)
	return hex(hsv(h*360, 1, 1))
}

// FlowRamp returns n hex colors that spread the full rainbow across the width and
// shift by phase (wrapping) — the seamless horizontal rainbow-scroll animation. n<=0
// → empty.
func FlowRamp(n int, phase float64) []string {
	out := make([]string, 0, max(n, 0))
	if n <= 0 {
		return out
	}
	for i := 0; i < n; i++ {
		out = append(out, HueColor(float64(i)/float64(n)+phase))
	}
	return out
}

// FlowRampW is FlowRamp with an explicit hue-arc SPAN (settings #8/#10: the band-width
// offset now bends the scroll/wave flows too). span scales how much of the hue wheel the
// flow sweeps across the width: span=1.0 sweeps the FULL 360° rainbow exactly once (and
// is BYTE-IDENTICAL to FlowRamp(n, phase), since multiplying the per-cell fraction by
// 1.0 is an exact float identity); span<1 sweeps a NARROWER arc (adjacent cells land on
// closer hues); span>1 wraps past 360° into a denser multi-cycle rainbow. phase still
// shifts the whole flow (wrapping via HueColor) so the animation loops seamlessly. n<=0
// → empty.
func FlowRampW(n int, phase, span float64) []string {
	out := make([]string, 0, max(n, 0))
	if n <= 0 {
		return out
	}
	for i := 0; i < n; i++ {
		out = append(out, HueColor(float64(i)/float64(n)*span+phase))
	}
	return out
}

// Dim scales a "#rrggbb" color's brightness by f (per channel, rounded and clamped
// to [0,255]) — f<1 darkens (breathing/pulse troughs), f>1 lightens (shimmer
// highlights). A malformed input is returned unchanged.
func Dim(c string, f float64) string {
	r, g, b, ok := parseHex(c)
	if !ok {
		return c
	}
	return hex(r*f, g*f, b*f)
}

// parseHex parses "#rrggbb" into RGB floats in [0,255]. ok is false for any other
// shape so callers can pass the value through unchanged.
func parseHex(c string) (r, g, b float64, ok bool) {
	if len(c) != 7 || c[0] != '#' {
		return 0, 0, 0, false
	}
	v, err := strconv.ParseUint(c[1:], 16, 32)
	if err != nil {
		return 0, 0, 0, false
	}
	return float64(v >> 16 & 0xff), float64(v >> 8 & 0xff), float64(v & 0xff), true
}

// lerp linearly interpolates between a and b by t in [0, 1].
func lerp(a, b, t float64) float64 {
	return a + (b-a)*t
}

// hex formats an RGB triple (each channel in [0, 255]) as a lowercase
// "#rrggbb" string, rounding and clamping each channel to a valid byte.
func hex(r, g, b float64) string {
	return fmt.Sprintf("#%02x%02x%02x", channel(r), channel(g), channel(b))
}

// channel rounds and clamps a floating-point color component to [0, 255].
func channel(v float64) uint8 {
	v = math.Round(v)
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// clamp01 clamps v to the [0, 1] range.
func clamp01(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}
