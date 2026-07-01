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

// Animation heartbeat (#45): ~15fps, flicker-free. The tick only reschedules while an
// animated mode is active (see onBannerAnimTick), so a static mode costs nothing and
// the bubbletea diff repaints only the banner's colored cells (no clears, no glitch).
const (
	bannerAnimInterval    = 66 * time.Millisecond // ~15fps
	bannerAnimCycleFrames = 45.0                  // frames per seamless loop (~3s)
)

type bannerAnimTickMsg struct{}

// animSpeedMin / animSpeedMax clamp the settings #52 animation SPEED multiplier so
// a fast speed can't run the repaint away (30fps cap) and a slow one still ticks
// (~2.5fps floor).
const (
	animSpeedFloorInterval = 33 * time.Millisecond  // 30fps cap
	animSpeedCeilInterval  = 400 * time.Millisecond // ~2.5fps floor
)

// animInterval is the banner animation tick period scaled by the persisted
// animation SPEED (settings #52): interval = clamp(bannerAnimInterval / speed).
// Faster speed → shorter interval → animFrame advances more often → every animated
// mode animates faster in wall-clock while the 45-frame seamless loop is preserved.
// A zero/unset speed normalizes to 1.0 so a zero-value Model is safe.
func (m Model) animInterval() time.Duration {
	sp := m.animSpeed
	if sp <= 0 {
		sp = 1.0
	}
	d := time.Duration(float64(bannerAnimInterval) / sp)
	if d < animSpeedFloorInterval {
		d = animSpeedFloorInterval
	}
	if d > animSpeedCeilInterval {
		d = animSpeedCeilInterval
	}
	return d
}

// bannerAnimCmd schedules the next banner animation tick at the speed-scaled
// interval (settings #52). It is a Model method (not a package func) so the tick
// cadence tracks the live m.animSpeed.
func (m Model) bannerAnimCmd() tea.Cmd {
	return tea.Tick(m.animInterval(), func(time.Time) tea.Msg { return bannerAnimTickMsg{} })
}

// effectiveBandWidth is the persisted gradient BAND-WIDTH (settings #52), or the
// gradient default when unset — so a zero-value Model renders the classic ~1/6
// band.
func (m Model) effectiveBandWidth() float64 {
	if m.bandWidth <= 0 {
		return gradient.NarrowBandWidth
	}
	return m.bandWidth
}

// bandOffset is the SIGNED, CENTERED band-width offset f∈[-1,+1] derived from the
// persisted absolute width (#52). f=0 is the default/center (+0%); f<0 pulls the
// gradient colors closer together, f>0 spreads them farther apart. It is the single
// control value the settings slider and the static-banner spread both read, kept
// bijective with m.bandWidth so no new persisted field/migration is needed.
func (m Model) bandOffset() float64 {
	return gradient.OffsetForWidth(m.effectiveBandWidth())
}

// bannerStatic renders the classic static cyan→purple banner with its endpoint hues
// spread/compressed by the signed band-width offset (#52). At +0% the endpoints are
// the literal gradFrom/gradTo, so the output is byte-identical to the legacy
// gradientText(plain, gradFrom, gradTo); moving the band-width slider recolors it live.
func (m Model) bannerStatic(plain string) string {
	from, to := spreadEndpoints(m.bandOffset())
	return gradientText(plain, from, to)
}

// animPhase grows ~1.0 per loop; the color math wraps it (HueColor) so animations
// loop seamlessly.
func (m Model) animPhase() float64 { return float64(m.animFrame) / bannerAnimCycleFrames }

// bannerView renders the decorated banner (font + ï + prefix art) in the current
// color mode. Static/dynamic are steady; the animated modes fold in animPhase.
func (m Model) bannerView() string {
	plain := bannerComposePlain(m.bannerFont, m.dottedI, m.prefixIdx)
	w := bannerRuneWidth(plain)
	if w < 1 {
		return m.bannerStatic(plain)
	}
	phase := m.animPhase()
	switch m.bannerColorMode {
	case colorDynamic:
		// PREVIEW (#47): the dynamic band keys off the PROJECTED × when recs are
		// space-selected (the same total the Projection panel shows), so the color
		// slides to preview the resolution the selection would reach; current × when
		// nothing is selected.
		return gradientTextRamp(plain, gradient.NarrowBandW(m.previewScoreMult(), gradient.DefaultMmax, w, m.effectiveBandWidth()))
	case colorScroll:
		// The full rainbow spread across the banner, flowing left — seamless loop.
		return gradientTextRamp(plain, gradient.FlowRamp(w, -phase))
	case colorHueCycle:
		// The whole wordmark is one hue that rotates smoothly through the rainbow.
		return gradientTextRamp(plain, uniformRamp(w, gradient.HueColor(phase)))
	case colorPulse:
		// The score-band, breathing. Animated modes are UNAFFECTED by selection (#47),
		// so this keys off the CURRENT × — only the steady dynamic mode previews.
		f := 0.45 + 0.55*(0.5+0.5*math.Sin(2*math.Pi*phase))
		return gradientTextRamp(plain, dimRamp(gradient.NarrowBandW(m.currentScoreMult(), gradient.DefaultMmax, w, m.effectiveBandWidth()), f))
	case colorWave:
		// A rainbow with a bright shimmer band sweeping across it.
		return gradientTextRamp(plain, shimmerRamp(gradient.FlowRamp(w, -phase*0.3), phase, w))
	default:
		return m.bannerStatic(plain)
	}
}

// currentScoreMult is the CURRENT headline tokenomics × (used by the animated
// score-keyed modes, which are unaffected by selection).
func (m Model) currentScoreMult() float64 {
	return m.snap.Rating.TokenomicsMultiplier
}

// previewScoreMult is the multiplier the DYNAMIC band colors off (#47): the PROJECTED
// × when ≥1 rec is space-selected (the same total projectionDelta / the Projection
// panel show), else the current ×. This makes the dynamic banner a live preview of
// the resolution the selection would reach.
func (m Model) previewScoreMult() float64 {
	if _, proj, _, ok := m.projectionDelta(); ok {
		return proj
	}
	return m.snap.Rating.TokenomicsMultiplier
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
