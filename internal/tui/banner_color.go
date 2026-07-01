package tui

import (
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/gradient"
)

// Banner color modes (#44/#45/#47). The banner's coloring is a cyclable, persisted
// MODE — one key ('C') cycles the whole list. Mode 0 (the DEFAULT) is the classic
// static cyan→purple gradient; mode 1 is the dynamic NARROW score-band (hue keyed to
// the tokenomics ×); modes 2+ are ANIMATED, driven by a flicker-free tick that runs
// ONLY while an animated mode is active (and pauses otherwise). bannerView is the
// single render seam the header uses; the static/piped dashboard always uses the
// default. The cycle is open-ended — new modes just append here.
type bannerColorMode int

const (
	colorStatic   bannerColorMode = iota // 0 classic cyan→purple (DEFAULT, first)
	colorDynamic                         // 1 dynamic narrow score-band (#44)
	colorScroll                          // 2 animated: rainbow flows/scrolls horizontally
	colorHueCycle                        // 3 animated: whole wordmark cycles hue (rainbow flow)
	colorPulse                           // 4 animated: score-band breathes (pulse)
	colorWave                            // 5 animated: rainbow with a shimmer highlight sweep
	bannerColorModeCount
)

// firstAnimatedMode is the first tick-driven mode; from here up needs the heartbeat.
const firstAnimatedMode = colorScroll

// animated reports whether a mode needs the animation tick.
func (c bannerColorMode) animated() bool {
	return c >= firstAnimatedMode && c < bannerColorModeCount
}

// bannerColorModeName is the short label shown in the footer / on a mode switch.
func bannerColorModeName(m bannerColorMode) string {
	switch m {
	case colorDynamic:
		return "dynamic"
	case colorScroll:
		return "scroll"
	case colorHueCycle:
		return "hue-cycle"
	case colorPulse:
		return "pulse"
	case colorWave:
		return "wave"
	default:
		return "static"
	}
}

// Animation heartbeat (#45): a CONSTANT high frame rate, flicker-free. The tick period
// is FIXED (never scaled by animSpeed) so the animation is always SMOOTH — the speed
// setting advances the phase per tick instead (see onBannerAnimTick), so even a very
// slow speed glides at full FPS rather than stepping choppily. The tick only reschedules
// while an animated mode is active (see onBannerAnimTick), so a static mode costs nothing
// and the bubbletea diff repaints only the banner's colored cells (no clears, no glitch).
const (
	bannerAnimInterval    = 66 * time.Millisecond // ~15fps, fixed refresh rate (speed-independent)
	bannerAnimCycleFrames = 45.0                  // phase units per seamless loop (~3s at speed 1.0)
)

type bannerAnimTickMsg struct{}

// animSpeedMin / animSpeedMax clamp the settings #52 animation SPEED multiplier so
// a fast speed can't run the phase away and a slow one still advances (a zero/unset
// speed normalizes to 1.0; a negative is impossible after the clamp).
const (
	animSpeedMin = 0.01
	animSpeedMax = 10.0
)

// effAnimSpeed is the EFFECTIVE animation speed used to advance the phase each tick:
// the persisted animation SPEED (settings #52) clamped to [animSpeedMin, animSpeedMax],
// with a zero/unset (or negative) value normalized to 1.0 so a zero-value Model animates
// at exactly today's speed. This scales how fast the phase PROGRESSES, NOT the tick rate,
// so the frame rate stays constant and smooth at every speed.
func (m Model) effAnimSpeed() float64 {
	sp := m.animSpeed
	if sp <= 0 {
		return 1.0
	}
	if sp < animSpeedMin {
		return animSpeedMin
	}
	if sp > animSpeedMax {
		return animSpeedMax
	}
	return sp
}

// bannerAnimCmd schedules the next banner animation tick at the FIXED refresh interval
// (bannerAnimInterval). The interval is deliberately independent of m.animSpeed: speed
// changes the per-tick phase advance (onBannerAnimTick), not the cadence, so the banner
// stays smooth at every speed.
func (m Model) bannerAnimCmd() tea.Cmd {
	return tea.Tick(bannerAnimInterval, func(time.Time) tea.Msg { return bannerAnimTickMsg{} })
}

// effectiveBandWidth is the DYNAMIC score-band width on the 0..1 rainbow axis derived
// from the signed offset (#8): gradient.WidthForOffset clamps the width to (0,1] and
// SATURATES for offset>1, so past +100% the dynamic band is already full-spectrum
// while the STATIC banner keeps spreading. At offset 0 it is exactly
// gradient.NarrowBandWidth (byte-exact identity), so a zero-value Model renders the
// classic ~1/6 band.
func (m Model) effectiveBandWidth() float64 {
	return gradient.WidthForOffset(m.bandOff)
}

// flowSpan is the hue-arc SPAN the SCROLL/WAVE flows sweep (#10), derived from the signed
// band-width offset so those animated modes respond to the band-width knob like the
// static/dynamic/pulse modes already do. span = 2^bandOffset: offset 0 → span 1.0 = the
// FULL 360° rainbow = byte-exact identity with today's FlowRamp; offset<0 → span<1
// (narrower arc, hues closer together); offset>0 → span>1 (flow wraps past 360° into a
// denser multi-cycle rainbow). At offset 0, math.Pow(2, 0) == 1.0 exactly, so a
// zero-value Model's scroll/wave banners are unchanged.
func (m Model) flowSpan() float64 {
	return math.Pow(2, m.bandOffset())
}

// bandOffset is the SIGNED, CENTERED band-width offset (#8), the persisted SOURCE OF
// TRUTH held live on the Model over the full [-3,+3] (±300%) range. f=0 is the
// default/center (+0%); f<0 pulls the gradient colors closer together, f>0 spreads
// them farther apart. It is the single control value the settings slider, the dynamic
// band width, and the static-banner spread all read.
func (m Model) bandOffset() float64 {
	return m.bandOff
}

// bannerStatic renders the classic static cyan→purple banner with its endpoint hues
// spread/compressed by the signed band-width offset (#52). At +0% the endpoints are
// the literal gradFrom/gradTo, so the output is byte-identical to the legacy
// gradientText(plain, gradFrom, gradTo); moving the band-width slider recolors it live.
func (m Model) bannerStatic(plain string) string {
	from, to := spreadEndpoints(m.bandOffset())
	// #9 hue-shift: rotate both endpoints around the wheel. At 0° rotateHue returns the
	// endpoints UNCHANGED, so the offset-0 / shift-0 banner stays byte-identical to today.
	from = rotateHue(from, m.hueShift)
	to = rotateHue(to, m.hueShift)
	return gradientText(plain, from, to)
}

// animPhase is the continuous FLOAT phase accumulator (grows ~1.0 per loop at speed
// 1.0); the color math wraps it (HueColor) so animations loop seamlessly. It advances
// by effAnimSpeed()/bannerAnimCycleFrames each fixed-rate tick, giving a smooth glide
// at every speed.
func (m Model) animPhase() float64 { return m.animPhaseAcc }

// bannerView renders the decorated banner (font + ï + prefix art) in the current
// color mode. Static/dynamic are steady; the animated modes fold in animPhase.
func (m Model) bannerView() string {
	plain := bannerComposePlain(m.bannerFont, m.dottedI, m.prefixIdx)
	w := bannerRuneWidth(plain)
	if w < 1 {
		return m.bannerStatic(plain)
	}
	phase := m.animPhase()
	// #9 hue-shift wraps EVERY dynamic/animated ramp: rotateRamp rotates each color by
	// m.hueShift, and at 0° returns the same slice unchanged (hard identity per mode).
	shift := m.hueShift
	switch m.bannerColorMode {
	case colorDynamic:
		// PREVIEW (#47): the dynamic band keys off the PROJECTED × when recs are
		// space-selected (the same total the Projection panel shows), so the color
		// slides to preview the resolution the selection would reach; current × when
		// nothing is selected.
		return gradientTextRamp(plain, rotateRamp(gradient.NarrowBandW(m.previewScoreMult(), gradient.DefaultMmax, w, m.effectiveBandWidth()), shift))
	case colorScroll:
		// The full rainbow spread across the banner, flowing left — seamless loop. The
		// band-width offset (#10) bends the swept hue-arc via flowSpan (identity at 0).
		return gradientTextRamp(plain, rotateRamp(gradient.FlowRampW(w, -phase, m.flowSpan()), shift))
	case colorHueCycle:
		// The whole wordmark is one hue that rotates smoothly through the rainbow.
		return gradientTextRamp(plain, rotateRamp(uniformRamp(w, gradient.HueColor(phase)), shift))
	case colorPulse:
		// The score-band, breathing. Animated modes are UNAFFECTED by selection (#47),
		// so this keys off the CURRENT × — only the steady dynamic mode previews.
		f := 0.45 + 0.55*(0.5+0.5*math.Sin(2*math.Pi*phase))
		return gradientTextRamp(plain, rotateRamp(dimRamp(gradient.NarrowBandW(m.currentScoreMult(), gradient.DefaultMmax, w, m.effectiveBandWidth()), f), shift))
	case colorWave:
		// A rainbow with a bright shimmer band sweeping across it. The band-width offset
		// (#10) bends the underlying flow's hue-arc via flowSpan (identity at 0).
		return gradientTextRamp(plain, rotateRamp(shimmerRamp(gradient.FlowRampW(w, -phase*0.3, m.flowSpan()), phase, w), shift))
	default:
		return m.bannerStatic(plain)
	}
}

// currentScoreMult is the headline tokenomics × the score-keyed banner modes color
// off (recstate #11 R3): the LIVE effective × once the user has toggled the effective
// active set, else the detected snapshot ×. So a SPACE toggle in the menu shifts the
// banner SCORE color along with every other tokenomics figure.
func (m Model) currentScoreMult() float64 {
	return m.headlineMult()
}

// previewScoreMult is the multiplier the DYNAMIC band colors off. With the recstate
// #11 redesign the effective × IS live (there is no separate what-if projection), so
// it is the same headline effective × the whole header uses.
func (m Model) previewScoreMult() float64 {
	return m.headlineMult()
}

// uniformRamp is n copies of a single color (hue-cycle paints the whole banner one
// rotating hue).
func uniformRamp(n int, c string) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = c
	}
	return out
}

// dimRamp scales every color in a ramp by f (pulse breathing).
func dimRamp(ramp []string, f float64) []string {
	out := make([]string, len(ramp))
	for i, c := range ramp {
		out[i] = gradient.Dim(c, f)
	}
	return out
}

// shimmerRamp brightens the cells near a highlight position that sweeps across with
// phase (seamless — the distance wraps), for the wave/shimmer mode.
func shimmerRamp(ramp []string, phase float64, n int) []string {
	if n <= 0 {
		return ramp
	}
	pos := (phase - math.Floor(phase)) * float64(n)
	const sigma = 3.0
	out := make([]string, len(ramp))
	for i, c := range ramp {
		d := math.Abs(float64(i) - pos)
		if d > float64(n)/2 { // wrap the distance so the sweep loops seamlessly
			d = float64(n) - d
		}
		f := 0.7 + 0.8*math.Exp(-(d*d)/(2*sigma*sigma))
		out[i] = gradient.Dim(c, f)
	}
	return out
}

// bannerRuneWidth is the widest line of a plain (uncolored) banner block in runes
// (FIGlet art is ASCII, so runes == cells) — the column count a ramp must span.
func bannerRuneWidth(plain string) int {
	w := 0
	for _, ln := range strings.Split(plain, "\n") {
		if n := len([]rune(ln)); n > w {
			w = n
		}
	}
	return w
}
