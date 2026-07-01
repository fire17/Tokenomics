package tui

// UX backlog #13 — Odometer Count-Up + Milestone Confetti.
//
// Two independent, self-contained "juice" primitives the dashboard can wire in
// without any cross-file state beyond a couple of Model fields:
//
//   1. Odometer — on load, roll a headline number (realized savings $ and/or
//      tokens-saved) up from zero to its real value over a short eased sweep, so
//      every open feels alive instead of snapping to a static figure.
//
//   2. Confetti — a ~1-second ANSI burst that fires ONCE when cumulative realized
//      savings crosses a round milestone ($100 / $500 / $1k), celebrating the
//      moment the user's frugality clears a bar.
//
// Both are pure/deterministic given their frame counter, cost nothing while idle
// (their tick self-cancels once done — the integrator simply stops rescheduling),
// and degrade cleanly on no-color terminals (lipgloss downsamples; stripping ANSI
// recovers the plain number). They lean on the package's existing palette/styles
// (valueStyle/accentStyle/dimStyle/okStyle/warnStyle) and fmtUSD helper.
//
// The render layer is deliberately caller-driven: the integrator decides WHERE to
// paint (e.g. the KPI/savings headline for the odometer, an overlay line above the
// banner for confetti) and WHEN to advance (tick handlers). Nothing here reads or
// mutates Model.

import (
	"fmt"
	"image/color"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

// ---------------------------------------------------------------------------
// Odometer
// ---------------------------------------------------------------------------

const (
	// odometerFrames is how many steps the count-up takes; odometerInterval is the
	// per-frame delay. ~24 frames × 40ms ≈ a ~1s sweep — long enough to read as
	// motion, short enough not to make the user wait for their numbers.
	odometerFrames   = 24
	odometerInterval = 40 * time.Millisecond
)

// OdometerTickMsg drives one step of the count-up. The integrator handles it in
// Update by calling Model.odometer.Advance() and, while !Done(), rescheduling
// OdometerTickCmd().
type OdometerTickMsg struct{}

// OdometerTickCmd schedules the next odometer frame.
func OdometerTickCmd() tea.Cmd {
	return tea.Tick(odometerInterval, func(time.Time) tea.Msg { return OdometerTickMsg{} })
}

// Odometer is the count-up animation state for the headline savings numbers. The
// zero value is a Done odometer that renders its targets at rest (so a Model with
// no explicit odometer, e.g. in tests, shows final values with no animation).
//
// Copy semantics: Odometer is a small value type; Advance returns a new copy, so
// the integrator assigns it back (m.odometer = m.odometer.Advance()).
type Odometer struct {
	frame        int     // 0..odometerFrames; odometerFrames == settled
	usdTarget    float64 // final realized-savings dollars
	tokensTarget int64   // final tokens-saved count
	running      bool    // false for the zero value → renders targets, no motion
}

// NewOdometer starts a count-up toward the given final values (typically
// snap.Savings.TotalUSD and snap.Savings.TokensSaved). Pair it with an initial
// OdometerTickCmd() from Init/load.
func NewOdometer(usdTarget float64, tokensTarget int64) Odometer {
	return Odometer{usdTarget: usdTarget, tokensTarget: tokensTarget, running: true}
}

// Done reports whether the sweep has settled (or was never started). Once Done,
// the integrator stops rescheduling the tick.
func (o Odometer) Done() bool { return !o.running || o.frame >= odometerFrames }

// Advance steps one frame forward, returning the updated odometer. Calling
// Advance on a Done odometer is a no-op.
func (o Odometer) Advance() Odometer {
	if o.Done() {
		return o
	}
	o.frame++
	return o
}

// progress is the eased 0..1 completion (easeOutCubic — fast start, gentle
// settle, the classic odometer feel). A Done/zero odometer is fully complete.
func (o Odometer) progress() float64 {
	if o.Done() {
		return 1
	}
	t := float64(o.frame) / float64(odometerFrames)
	inv := 1 - t
	return 1 - inv*inv*inv
}

// USD is the current interpolated dollar figure for this frame.
func (o Odometer) USD() float64 { return o.usdTarget * o.progress() }

// Tokens is the current interpolated tokens-saved figure for this frame.
func (o Odometer) Tokens() int64 { return int64(math.Round(float64(o.tokensTarget) * o.progress())) }

// RenderUSD renders the current dollar figure styled for a headline: accent while
// rolling, settled value color once done. Uses fmtUSD for consistent formatting.
func (o Odometer) RenderUSD() string {
	s := fmtUSD(o.USD())
	if o.Done() {
		return valueStyle.Render(s)
	}
	return accentStyle.Render(s)
}

// RenderTokens renders the current tokens-saved figure with thousands separators
// and a dim "tok" suffix — accent while rolling, settling to value color.
func (o Odometer) RenderTokens() string {
	num := groupThousands(o.Tokens())
	if o.Done() {
		return valueStyle.Render(num) + dimStyle.Render(" tok")
	}
	return accentStyle.Render(num) + dimStyle.Render(" tok")
}

// groupThousands formats an int64 with comma group separators (12345 → "12,345").
func groupThousands(n int64) string {
	neg := n < 0
	if neg {
		n = -n
	}
	digits := fmt.Sprintf("%d", n)
	var b strings.Builder
	if neg {
		b.WriteByte('-')
	}
	pre := len(digits) % 3
	if pre == 0 {
		pre = 3
	}
	b.WriteString(digits[:pre])
	for i := pre; i < len(digits); i += 3 {
		b.WriteByte(',')
		b.WriteString(digits[i : i+3])
	}
	return b.String()
}

// ---------------------------------------------------------------------------
// Milestone confetti
// ---------------------------------------------------------------------------

// ConfettiMilestones are the round cumulative-savings bars ($) whose crossing
// triggers a celebratory burst. Ascending.
var ConfettiMilestones = []float64{100, 500, 1000}

const (
	// confettiFrames × confettiInterval ≈ 1s burst, per the backlog spec.
	confettiFrames   = 25
	confettiInterval = 40 * time.Millisecond
	confettiWidth    = 40 // default painting width when the caller passes <= 0
)

// confettiGlyphs / confettiColors are the sprinkle alphabet and palette (reusing
// the package's distinct hues) the burst scatters.
var (
	confettiGlyphs = []rune("*+.'`o°•✦✧")
	confettiColors = []color.Color{colAccent, colProjection, colWarn, colHeader, colOK, lipgloss.Color("#5AB0FF")}
)

// ConfettiTickMsg drives one frame of the burst. The integrator handles it by
// calling Model.confetti.Advance() and, while Active(), rescheduling
// ConfettiTickCmd().
type ConfettiTickMsg struct{}

// ConfettiTickCmd schedules the next confetti frame.
func ConfettiTickCmd() tea.Cmd {
	return tea.Tick(confettiInterval, func(time.Time) tea.Msg { return ConfettiTickMsg{} })
}

// Confetti is the burst animation state. The zero value is inactive and renders
// nothing, so a Model that never triggers a burst pays nothing.
type Confetti struct {
	frame     int
	milestone float64 // the crossed bar, for the celebratory label
	active    bool
}

// CrossedMilestone returns the highest ConfettiMilestone strictly above prev and
// at-or-below cur (i.e. a bar the cumulative savings just cleared), or 0 if none.
// The integrator calls this on the existing snapshot-reload tick with the old and
// new savings.TotalUSD; a non-zero result means "fire a burst".
func CrossedMilestone(prev, cur float64) float64 {
	crossed := 0.0
	for _, m := range ConfettiMilestones {
		if prev < m && cur >= m {
			crossed = m // keep climbing → the highest bar crossed wins
		}
	}
	return crossed
}

// NewConfetti starts a burst celebrating the given milestone. Pair it with an
// initial ConfettiTickCmd().
func NewConfetti(milestone float64) Confetti {
	return Confetti{milestone: milestone, active: true}
}

// Active reports whether the burst is still playing. Once false, the integrator
// stops rescheduling the tick (and typically clears the field).
func (c Confetti) Active() bool { return c.active && c.frame < confettiFrames }

// Advance steps the burst one frame, returning the updated state. On the final
// frame it deactivates so Active() flips false and the tick loop ends.
func (c Confetti) Advance() Confetti {
	if !c.Active() {
		c.active = false
		return c
	}
	c.frame++
	if c.frame >= confettiFrames {
		c.active = false
	}
	return c
}

// Render paints one frame of the burst as a single line `width` runes wide: a
// deterministic-but-lively scatter of colored sprinkles (density peaks mid-burst
// then thins as it "falls"), with the milestone label riding in the middle. An
// inactive burst renders "". width <= 0 falls back to confettiWidth.
//
// Determinism: the scatter is a pure function of (frame, column) via a small
// integer hash, so re-rendering the same frame is stable (no flicker) yet each
// frame differs.
func (c Confetti) Render(width int) string {
	if !c.Active() {
		return ""
	}
	if width <= 0 {
		width = confettiWidth
	}

	// Density envelope: rise to a peak near frame ~1/3, then decay — so the burst
	// pops then settles. Ranges roughly 0.15..0.6 fill.
	t := float64(c.frame) / float64(confettiFrames)
	env := math.Sin(math.Pi * math.Min(t*1.3, 1)) // 0→1→~0 over the burst
	density := 0.15 + 0.45*env

	label := fmt.Sprintf(" 🎉 $%d milestone! ", int(c.milestone))
	labelRunes := []rune(label)
	labelStart := (width - len(labelRunes)) / 2
	if labelStart < 0 {
		labelStart = 0
	}
	labelEnd := labelStart + len(labelRunes)

	var b strings.Builder
	for col := 0; col < width; col++ {
		if col >= labelStart && col < labelEnd {
			// Center label: accent, bold, so the reason for the party is legible.
			b.WriteString(accentStyle.Render(string(labelRunes[col-labelStart])))
			continue
		}
		h := confettiHash(c.frame, col)
		// Map hash to a 0..1 draw; below density → sprinkle, else blank.
		if float64(h%1000)/1000.0 < density {
			g := confettiGlyphs[h%uint32(len(confettiGlyphs))]
			col2 := confettiColors[(h/7)%uint32(len(confettiColors))]
			b.WriteString(lipgloss.NewStyle().Foreground(col2).Render(string(g)))
		} else {
			b.WriteByte(' ')
		}
	}
	return b.String()
}

// confettiHash is a tiny deterministic mixer over (frame, col) → uint32, giving
// each cell a stable pseudo-random value per frame without importing math/rand or
// carrying seed state.
func confettiHash(frame, col int) uint32 {
	x := uint32(frame)*73856093 ^ uint32(col)*19349663 ^ 0x9E3779B1
	x ^= x >> 15
	x *= 0x2C1B3C6D
	x ^= x >> 12
	x *= 0x297A2D39
	x ^= x >> 15
	return x
}
