package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tokenomics"
)

// Settings screen (#52). A dedicated, self-documenting in-CLI screen that
// consolidates every persisted TUI preference into one navigable list. It is a
// sub-view (viewSettings) opened with the global 'S' (alias ',') key and rendered
// through composeScreen, so the REAL header banner draws on top of the list and
// every change previews live in that banner (no separate preview renderer).
//
// Each knob persists through the existing profile.Profile + save*() Cmd pattern
// already used by font/color/status/tips, so "the current live value becomes the
// default across launches" comes for free. Two brand-new controls are the
// headliners: per-run animation SPEED (scales the ~15fps banner tick) and gradient
// BAND-WIDTH (parameterizes gradient.NarrowBand).

// settingKind identifies each row so updateSettings can dispatch on the focused one.
type settingKind int

const (
	setFont settingKind = iota
	setDottedI
	setPrefix
	setColorMode
	setAnimSpeed
	setBandWidth
	setHueShift
	setStatusMode
	setTips
	setWatchInterval
	setRelnotes // #12 — opens the scrollable release-notes section
	setReset
)

// settingRow is one line in the settings list: its kind, an accent label, and a
// per-setting help line.
type settingRow struct {
	kind  settingKind
	label string
	help  string
}

// settingsRows is the ordered list of rows shown in the settings screen. The order
// is fixed for a stable, learnable layout; the reset action is always last.
func settingsRows() []settingRow {
	return []settingRow{
		{setFont, "Banner font", "FIGlet font for the wordmark"},
		{setDottedI, "Dotted ï", "Overlay a diaeresis on the banner i (Tokenomics ↔ Tokenomïcs)"},
		{setPrefix, "Prefix glyph", "Decorative accent left of the wordmark"},
		{setColorMode, "Colors", "static · dynamic · scroll · hue-cycle · pulse · wave"},
		{setAnimSpeed, "Anim speed", "How fast scroll/hue/pulse/wave animate (animated modes only)"},
		{setBandWidth, "Band width", "How close/far apart the score-band colors sit"},
		{setHueShift, "Hue shift", "Rotate the banner gradient's hue around the color wheel (all modes)"},
		{setStatusMode, "Status line", "Bottom line: next-action / live value / clock+context"},
		{setTips, "Tips", "Rotating tips line in the bottom cluster (T = next tip)"},
		{setWatchInterval, "Refresh every", "How often watch mode (w) reloads data"},
		{setRelnotes, "Release notes", "Read every version — scrollable (j/k · wheel), live-refreshing on reload"},
		{setReset, "Reset all", "Restore every setting to its default"},
	}
}

// ---- value ladders for the numeric knobs (preset steps, #52 MVP) ----

// animSpeedSteps is the GEOMETRIC 0.01×–10× ladder the anim-speed knob walks (#8): a
// wide, perceptually-even span that INCLUDES 1.0 EXACTLY as a real rung (index 11), so
// the default speed is always reachable. ~21 rungs; effAnimSpeed clamps to
// [animSpeedMin, animSpeedMax] = [0.01, 10].
var animSpeedSteps = []float64{0.01, 0.02, 0.03, 0.05, 0.075, 0.1, 0.15, 0.25, 0.4, 0.6, 0.8, 1.0, 1.25, 1.6, 2.0, 2.5, 3.2, 4.0, 5.0, 7.0, 10.0}

// bandOffsetSteps is the SIGNED, CENTERED offset ladder the band-width knob walks (#8):
// 41 symmetric rungs from -3.00 to +3.00 in 0.15 steps, so the CENTER rung (index 20)
// is EXACTLY 0.00 = +0% = the default and each ←/→ tick is 15% (STRONGER per tick). The
// adjusted value IS the persisted source of truth (m.bandOff); it feeds the dynamic
// width via gradient.WidthForOffset (saturating past +100%) and the static spread via
// spreadEndpoints (full ±3 range).
var bandOffsetSteps = buildBandOffsetSteps()

func buildBandOffsetSteps() []float64 {
	const n = 41 // odd → a true center rung at index 20 (offset 0.00)
	steps := make([]float64, n)
	for i := range steps {
		steps[i] = float64(i-(n-1)/2) * 0.15
	}
	return steps
}

// hueShiftSteps is the SIGNED, CENTERED hue-shift ladder the hue knob walks (#9):
// 73 symmetric rungs from -180° to +180° in 5° steps, so the CENTER rung (index 36)
// is EXACTLY 0° = the default/identity and each ←/→ tick rotates the hue 5°. The value
// IS the persisted source of truth (m.hueShift, degrees); it feeds rotateHue/rotateRamp
// which globally rotate every banner color mode (0° = hard no-op).
var hueShiftSteps = buildHueShiftSteps()

func buildHueShiftSteps() []float64 {
	const n = 73 // odd → a true center rung at index 36 (0°)
	steps := make([]float64, n)
	for i := range steps {
		steps[i] = float64(i-(n-1)/2) * 5
	}
	return steps
}

// hueSliderCells is the hue-shift slider's track width (in cells): a LONGER, ODD 73-cell
// track so its handle has a true middle cell (index 36) dead-center at 0°, and — since it
// equals the 73-rung ladder length — every rung maps 1:1 to a track cell (the mouse
// round-trips cleanly). settingsTrackX0() is shared, so it stays aligned with the other
// sliders; hueSliderIdxAt does the hit-test against this width (not settingsSliderCells).
const hueSliderCells = 73

// watchSteps is the refresh-interval ladder.
var watchSteps = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second, 60 * time.Second}

// settingsSliderCells is the track width (in cells) of every numeric-knob slider — a
// single known constant so the mouse hit-test can map an X column back to a ladder
// rung deterministically (#4). It is LONGER and ODD (41) so the centered band-width
// handle has a true middle cell (index 20) that sits dead-center at +0% (#52).
const settingsSliderCells = 41

// nearestFloatIdx returns the index of the ladder rung closest to v.
func nearestFloatIdx(steps []float64, v float64) int {
	best, bestD := 0, math.MaxFloat64
	for i, s := range steps {
		if d := absF(s - v); d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

func nearestDurIdx(steps []time.Duration, v time.Duration) int {
	best, bestD := 0, time.Duration(1<<62)
	for i, s := range steps {
		d := s - v
		if d < 0 {
			d = -d
		}
		if d < bestD {
			best, bestD = i, d
		}
	}
	return best
}

func absF(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

func clampIdx(i, n int) int {
	if i < 0 {
		return 0
	}
	if i >= n {
		return n - 1
	}
	return i
}

// clamp01 clamps a fraction to [0,1] (#4 slider geometry).
func clamp01(f float64) float64 {
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

// toggleSettings opens the settings screen (remembering the current view so esc/S
// returns to it) or closes it. Clear once because the panel geometry differs.
func (m Model) toggleSettings() (tea.Model, tea.Cmd) {
	if m.view == viewSettings {
		m.view = m.prevView
		m.settingsRelnotes = false // #12 leave the release-notes sub-pane on close
		return m, tea.ClearScreen
	}
	m.prevView = m.view
	m.view = viewSettings
	m.settingsIdx = 0
	m.settingsNotice = ""
	m.settingsDragRow = -1     // #4 no drag in progress on open
	m.settingsRelnotes = false // #12 always open on the settings list, not the notes pane
	return m, tea.ClearScreen
}

// updateSettings handles key input while the settings screen is focused: up/down
// moves the cursor, left/right (or -/+) adjusts the focused knob, enter toggles or
// cycles it, R resets everything, and esc closes back to the previous view.
func (m Model) updateSettings(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	// #12: while the scrollable release-notes sub-pane is open it owns every key —
	// j/k/g/G scroll, esc/b return to the settings list (q/S are handled globally).
	if m.settingsRelnotes {
		return m.updateRelnotes(msg)
	}
	rows := settingsRows()
	switch msg.String() {
	case "esc":
		m.view = m.prevView
		return m, tea.ClearScreen
	case "up", "k":
		if m.settingsIdx > 0 {
			m.settingsIdx--
		}
		return m, nil
	case "down", "j":
		if m.settingsIdx < len(rows)-1 {
			m.settingsIdx++
		}
		return m, nil
	case "left", "h", "-", "_":
		return m.adjustSetting(rows[m.settingsIdx].kind, -1)
	case "right", "l", "+", "=":
		return m.adjustSetting(rows[m.settingsIdx].kind, +1)
	case "enter", " ", "space":
		return m.activateSetting(rows[m.settingsIdx].kind)
	case "R":
		return m.resetSettings()
	}
	return m, nil
}

// ---- #12 RELEASE-NOTES section (scrollable, inside Settings) ----

// openRelnotes drills from the settings list into the scrollable release-notes pane
// (reachable from the "Release notes" row via enter/space/←/→/click). It resets the
// scroll to the top and clears once because the pane geometry differs from the list.
func (m Model) openRelnotes() (tea.Model, tea.Cmd) {
	m.settingsRelnotes = true
	m.relnotesScroll = 0
	m.settingsNotice = ""
	return m, tea.ClearScreen
}

// updateRelnotes handles keys while the release-notes pane is focused: j/k (and the
// arrows) scroll one line, g/G jump to top/bottom, esc/b return to the settings list.
func (m Model) updateRelnotes(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "b":
		m.settingsRelnotes = false
		return m, tea.ClearScreen
	case "down", "j":
		if m.relnotesScroll < m.relnotesMaxScroll() {
			m.relnotesScroll++
		}
	case "up", "k":
		if m.relnotesScroll > 0 {
			m.relnotesScroll--
		}
	case "g", "home":
		m.relnotesScroll = 0
	case "G", "end":
		m.relnotesScroll = m.relnotesMaxScroll()
	}
	return m, nil
}

// relnotesLines builds the release-notes content as individual lines (so it can be
// scrolled): a header, then EVERY version from the embedded RELEASE_NOTES.md via
// tokenomics.Entries() — title + concise body — so it live-refreshes on a dev reload.
func (m Model) relnotesLines() []string {
	out := []string{
		panelTitleStyle.Render("Release notes") + dimStyle.Render("  — every version (live-refreshes on reload)"),
		"",
	}
	entries := tokenomics.Entries()
	if len(entries) == 0 {
		return append(out, dimStyle.Render("no release notes found"))
	}
	for _, e := range entries {
		out = append(out, accentStyle.Render(e.Title))
		for _, bl := range strings.Split(e.Body, "\n") {
			if bl != "" {
				out = append(out, valueStyle.Render(bl))
			}
		}
		out = append(out, "")
	}
	return out
}

// relnotesInnerH is the scroll-window height for the release-notes pane: the terminal
// height minus the header, the pinned footer+status, the box border, and the hint line
// (mirrors helpInnerH so the two scroll views clip consistently).
func (m Model) relnotesInnerH() int {
	h := m.height - lipgloss.Height(m.headerView()) - 2 /*footer+status*/ - 2 /*border*/ - 2 /*hint+margin*/
	if h < 6 {
		h = 6
	}
	return h
}

// relnotesMaxScroll is the furthest the pane can scroll (0 when it all fits).
func (m Model) relnotesMaxScroll() int {
	if mx := len(m.relnotesLines()) - m.relnotesInnerH(); mx > 0 {
		return mx
	}
	return 0
}

// relnotesView renders the scrollable release-notes pane: the notes clipped to a
// window at m.relnotesScroll with ▲/▼ indicators when there is more, and a hint line.
// Drawn through composeScreen (like settingsView) so the real banner stays on top.
func (m Model) relnotesView() string {
	lines := m.relnotesLines()
	innerH := m.relnotesInnerH()
	off := m.relnotesScroll
	if mx := len(lines) - innerH; off > mx {
		off = mx
	}
	if off < 0 {
		off = 0
	}
	end := off + innerH
	if end > len(lines) {
		end = len(lines)
	}

	hint := dimStyle.Render("press esc to return to settings")
	if len(lines) > innerH {
		up, down := " ", " "
		if off > 0 {
			up = "▲"
		}
		if end < len(lines) {
			down = "▼"
		}
		hint = accentStyle.Render(up+down) + dimStyle.Render(" j/k · wheel scroll · esc back to settings")
	}
	return panelBoxStyle.Render(strings.Join(lines[off:end], "\n") + "\n\n" + hint)
}

// adjustSetting changes the focused knob by dir (-1 left / +1 right) and returns
// the persist Cmd(s). Toggles flip regardless of direction; ladders step; cyclers
// wrap.
func (m Model) adjustSetting(kind settingKind, dir int) (tea.Model, tea.Cmd) {
	m.settingsNotice = "saved ✓"
	switch kind {
	case setFont:
		if dir < 0 {
			m.bannerFont = prevFont(m.bannerFont)
		} else {
			m.bannerFont = nextFont(m.bannerFont)
		}
		if m.ready {
			m.relayout()
		}
		return m, tea.Batch(m.persistFontCmd(), tea.ClearScreen)
	case setDottedI:
		return m.toggleDottedISetting()
	case setPrefix:
		n := len(bannerPrefixes)
		m.prefixIdx = ((m.prefixIdx+dir)%n + n) % n
		if m.ready {
			m.relayout()
		}
		return m, tea.Batch(m.persistPrefixIdxCmd(), tea.ClearScreen)
	case setColorMode:
		n := int(bannerColorModeCount)
		return m.setColorMode(bannerColorMode(((int(m.bannerColorMode)+dir)%n + n) % n))
	case setAnimSpeed:
		i := clampIdx(nearestFloatIdx(animSpeedSteps, m.animSpeed)+dir, len(animSpeedSteps))
		m.animSpeed = animSpeedSteps[i]
		return m, m.persistAnimSpeedCmd()
	case setBandWidth:
		// #8: step the SIGNED offset ladder directly — the offset IS the source of truth.
		i := clampIdx(nearestFloatIdx(bandOffsetSteps, m.bandOff)+dir, len(bandOffsetSteps))
		m.bandOff = bandOffsetSteps[i]
		return m, m.persistBandOffsetCmd()
	case setHueShift:
		// #9: step the SIGNED degree ladder directly — the hue shift IS the source of truth.
		i := clampIdx(nearestFloatIdx(hueShiftSteps, m.hueShift)+dir, len(hueShiftSteps))
		m.hueShift = hueShiftSteps[i]
		return m, m.persistHueShiftCmd()
	case setStatusMode:
		n := int(statusModeCount)
		return m.setStatusMode(statusMode(((int(m.statusMode)+dir)%n + n) % n))
	case setTips:
		return m.toggleTipsDisabled()
	case setWatchInterval:
		i := clampIdx(nearestDurIdx(watchSteps, m.effectiveInterval())+dir, len(watchSteps))
		m.watchInterval = watchSteps[i]
		return m, m.persistWatchIntervalCmd()
	case setRelnotes:
		// #12: the release-notes row is a "drill-in", not a value knob — ←/→ opens it too.
		return m.openRelnotes()
	case setReset:
		m.settingsNotice = ""
		return m, nil // reset is enter/R only, not an adjust
	}
	return m, nil
}

// activateSetting handles enter/space on the focused row: toggles flip, cyclers
// advance forward, and the reset row resets.
func (m Model) activateSetting(kind settingKind) (tea.Model, tea.Cmd) {
	switch kind {
	case setDottedI, setTips:
		return m.adjustSetting(kind, +1) // toggles ignore direction
	case setRelnotes:
		return m.openRelnotes() // #12 — drill into the scrollable release-notes section
	case setReset:
		return m.resetSettings()
	default:
		return m.adjustSetting(kind, +1)
	}
}

// toggleDottedISetting flips the banner ï wordmark and persists it (was live-only).
func (m Model) toggleDottedISetting() (tea.Model, tea.Cmd) {
	m.dottedI = !m.dottedI
	if m.ready {
		m.relayout()
	}
	return m, tea.Batch(m.persistDottedICmd(), tea.ClearScreen)
}

// setColorMode sets the banner color mode (restarting the animation cleanly and
// starting the heartbeat when entering an animated mode) and persists it.
func (m Model) setColorMode(mode bannerColorMode) (tea.Model, tea.Cmd) {
	m.bannerColorMode = mode
	m.animPhaseAcc = 0.0
	cmds := []tea.Cmd{m.persistBannerColorModeCmd()}
	if m.bannerColorMode.animated() {
		cmds = append(cmds, m.bannerAnimCmd())
	}
	return m, tea.Batch(cmds...)
}

// setStatusMode sets the bottom status-line mode (starting the clock tick when
// entering context mode) and persists it.
func (m Model) setStatusMode(mode statusMode) (tea.Model, tea.Cmd) {
	m.statusMode = mode
	cmds := []tea.Cmd{m.persistStatusModeCmd()}
	if m.statusMode == statusContext {
		cmds = append(cmds, clockTickCmd())
	}
	return m, tea.Batch(cmds...)
}

// resetSettings restores DefaultBannerFont and every Profile knob to its
// zero/default, relayouts + clears, and fires all save* Cmds so the reset persists.
func (m Model) resetSettings() (tea.Model, tea.Cmd) {
	m.bannerFont = DefaultBannerFont
	m.dottedI = false
	m.prefixIdx = 0
	m.bannerColorMode = colorStatic
	m.animPhaseAcc = 0.0
	m.animSpeed = 1.0
	m.bandOff = 0  // center / +0% default
	m.hueShift = 0 // #9 center / +0° default (identity)
	m.statusMode = statusNextAction
	m.tipsDisabled = false
	m.watchInterval = 0 // 0 → the built-in default via effectiveInterval
	if m.ready {
		m.relayout()
	}
	m.settingsNotice = "reset ✓"
	return m, tea.Batch(
		m.persistFontCmd(),
		m.persistDottedICmd(),
		m.persistPrefixIdxCmd(),
		m.persistBannerColorModeCmd(),
		m.persistAnimSpeedCmd(),
		m.persistBandOffsetCmd(),
		m.persistHueShiftCmd(),
		m.persistStatusModeCmd(),
		m.persistTipsDisabledCmd(),
		m.persistWatchIntervalCmd(),
		tea.ClearScreen,
	)
}

// ---- persist Cmds for the settings-only knobs (off the render path; nil-safe) ----

func (m Model) persistDottedICmd() tea.Cmd {
	save := m.saveBannerDottedI
	if save == nil {
		return nil
	}
	v := m.dottedI
	return func() tea.Msg { _ = save(v); return nil }
}

func (m Model) persistPrefixIdxCmd() tea.Cmd {
	save := m.saveBannerPrefixIdx
	if save == nil {
		return nil
	}
	v := m.prefixIdx
	return func() tea.Msg { _ = save(v); return nil }
}

func (m Model) persistAnimSpeedCmd() tea.Cmd {
	save := m.saveAnimSpeed
	if save == nil {
		return nil
	}
	v := m.animSpeed
	return func() tea.Msg { _ = save(v); return nil }
}

func (m Model) persistBandOffsetCmd() tea.Cmd {
	save := m.saveBandOffset
	if save == nil {
		return nil
	}
	v := m.bandOff
	return func() tea.Msg { _ = save(v); return nil }
}

func (m Model) persistHueShiftCmd() tea.Cmd {
	save := m.saveHueShift
	if save == nil {
		return nil
	}
	v := m.hueShift
	return func() tea.Msg { _ = save(v); return nil }
}

func (m Model) persistWatchIntervalCmd() tea.Cmd {
	save := m.saveWatchInterval
	if save == nil {
		return nil
	}
	sec := int(m.watchInterval / time.Second) // 0 when unset → the built-in default
	return func() tea.Msg { _ = save(sec); return nil }
}

// ---- rendering ----

// settingValue is the current human-readable value string for a row.
func (m Model) settingValue(kind settingKind) string {
	switch kind {
	case setFont:
		return ResolveFont(m.bannerFont)
	case setDottedI:
		return onOff(m.dottedI)
	case setPrefix:
		if name := bannerPrefixName(m.prefixIdx); name != "" {
			return bannerPrefixLabel(m.prefixIdx) + " " + name
		}
		return "none"
	case setColorMode:
		return bannerColorModeName(m.bannerColorMode)
	case setAnimSpeed:
		v := m.animSpeed
		if v <= 0 {
			v = 1.0
		}
		s := sliderBar(m.animSpeedFrac(), settingsSliderCells) + "  " + fmt.Sprintf("%.2f×", v)
		if !m.bannerColorMode.animated() {
			s += dimStyle.Render("  (static mode)")
		}
		return s
	case setBandWidth:
		// #8: TRACK FIRST — exactly like the anim/watch rows — so all three slider tracks
		// start at the SAME column (settingsTrackX0) and the mouse hit-test lines up with
		// the rendered handle (no right-offset). The direction hint moves INTO the readout
		// AFTER the track ("-40% closer", "+0%", "+65% farther"). norm = offset/3 maps the
		// full [-3,+3] range across the centered track.
		f := m.bandOffset()
		bar := centeredSliderBar(f/3.0, settingsSliderCells)
		pct := int(math.Round(f * 100))
		readout := fmt.Sprintf("%+d%%", pct)
		switch {
		case pct < 0:
			readout += dimStyle.Render(" closer")
		case pct > 0:
			readout += dimStyle.Render(" farther")
		}
		return bar + "  " + readout
	case setHueShift:
		// #9: TRACK FIRST (like the band-width row) so the track starts at the shared
		// settingsTrackX0() and the mouse hit-test lines up with the rendered handle. The
		// readout AFTER the track is SIGNED DEGREES ("-60°","+0°","+120°"). norm = deg/180
		// maps the full [-180,+180] range across the centered 73-cell track.
		deg := m.hueShift
		bar := centeredSliderBar(deg/180.0, hueSliderCells)
		return bar + "  " + fmt.Sprintf("%+d°", int(math.Round(deg)))
	case setStatusMode:
		return statusModeName(m.statusMode)
	case setTips:
		if m.tipsDisabled {
			return "hidden"
		}
		return "shown"
	case setWatchInterval:
		return sliderBar(m.watchFrac(), settingsSliderCells) + "  " + m.effectiveInterval().String()
	case setRelnotes:
		return dimStyle.Render(fmt.Sprintf("press enter — %d versions", len(tokenomics.Entries())))
	case setReset:
		return dimStyle.Render("press enter / R")
	}
	return ""
}

// onOff formats a bool as on/off.
func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

// sliderBar renders a horizontal slider TRACK of `cells` cells: the portion left of
// the handle is filled (━), the handle marks the current rung (●), and the rest is an
// empty track (─). The returned string has NO surrounding padding, so its first cell
// is column 0 of the value slot — the anchor the mouse hit-test relies on (#4).
func sliderBar(frac float64, cells int) string {
	frac = clamp01(frac)
	pos := int(frac*float64(cells-1) + 0.5)
	pos = clampIdx(pos, cells)
	var b strings.Builder
	if pos > 0 {
		b.WriteString(accentStyle.Render(strings.Repeat("━", pos)))
	}
	b.WriteString(accentStyle.Render("●"))
	if rest := cells - 1 - pos; rest > 0 {
		b.WriteString(dimStyle.Render(strings.Repeat("─", rest)))
	}
	return b.String()
}

// centeredSliderBar renders a CENTERED slider TRACK of `cells` cells for a signed
// value f∈[-1,+1] (#52): the untouched center cell shows a ┼ tick, the handle (●)
// sits at the position f maps to, and the cells BETWEEN center and handle are filled
// (━) so the fill grows LEFT for f<0 and RIGHT for f>0. At f=0 the handle sits dead
// center. Like sliderBar, it emits no surrounding padding.
func centeredSliderBar(f float64, cells int) string {
	if cells < 1 {
		cells = 1
	}
	c := (cells - 1) / 2 // center index
	pos := clampIdx(c+int(math.Round(f*float64(c))), cells)
	lo, hi := c, pos
	if lo > hi {
		lo, hi = hi, lo
	}
	var b strings.Builder
	for i := 0; i < cells; i++ {
		switch {
		case i == pos:
			b.WriteString(accentStyle.Render("●"))
		case i >= lo && i <= hi:
			b.WriteString(accentStyle.Render("━"))
		case i == c:
			b.WriteString(dimStyle.Render("┼"))
		default:
			b.WriteString(dimStyle.Render("─"))
		}
	}
	return b.String()
}

// animSpeedFrac / watchFrac map the current value of each numeric knob onto its ladder
// as a [0,1] fraction, so the slider handle marks the live rung. The band-width knob is
// centered (see centeredSliderBar, fed norm = offset/3) rather than a [0,1] frac.
func (m Model) animSpeedFrac() float64 {
	return float64(nearestFloatIdx(animSpeedSteps, m.animSpeed)) / float64(len(animSpeedSteps)-1)
}

func (m Model) watchFrac() float64 {
	return float64(nearestDurIdx(watchSteps, m.effectiveInterval())) / float64(len(watchSteps)-1)
}

// numericSetting reports whether a row is a slider-backed numeric knob (the three
// controls that support click/drag on their track).
func numericSetting(kind settingKind) bool {
	switch kind {
	case setAnimSpeed, setBandWidth, setHueShift, setWatchInterval:
		return true
	}
	return false
}

// settingsLabelW is the shared max-label width used both to render the aligned rows
// and to compute the slider track's absolute column for the mouse hit-test (#4).
func settingsLabelW() int {
	w := 0
	for _, r := range settingsRows() {
		if n := lipgloss.Width(r.label); n > w {
			w = n
		}
	}
	return w
}

// ---- #4 SETTINGS MOUSE hit-test (deterministic from the composeScreen geometry) ----

// settingsContentY0 is the Y of the settings box's FIRST content line (the title):
// the rows drawn above the box (optional reload banner + header) plus the box's top
// border. panelBoxStyle has no vertical padding, so this is exact.
func (m Model) settingsContentY0() int {
	topOffset := 0
	if m.showReloadBanner {
		topOffset += lipgloss.Height(m.reloadBannerView())
	}
	topOffset += lipgloss.Height(m.headerView())
	return topOffset + 1 // +1 = box top border
}

// settingsRowY is the terminal Y of row i's line, given the focused row. The +2 skips
// the title+blank; a focus help line is inserted AFTER the focused row, so every row
// past the cursor shifts down by one.
func (m Model) settingsRowY(i int) int {
	y := m.settingsContentY0() + 2 + i
	if i > m.settingsIdx {
		y++
	}
	return y
}

// settingsRowAt maps a click Y back to a settings row index (false when the click
// misses every row line).
func (m Model) settingsRowAt(y int) (int, bool) {
	for i := range settingsRows() {
		if m.settingsRowY(i) == y {
			return i, true
		}
	}
	return 0, false
}

// settingsTrackX0 is the absolute column of the slider track's FIRST cell:
// box border+pad (2) + cursor (2) + label (labelW) + the "   " gap (3). The cursor is
// always 2 cells (focused "▸ " / unfocused "  "), so the track never shifts on focus.
func settingsTrackX0() int {
	return settingsLabelW() + 7
}

// settingsSliderIdxAt maps a mouse column x to the nearest ladder rung for a numeric
// row of length n rungs.
func settingsSliderIdxAt(x, n int) int {
	frac := clamp01(float64(x-settingsTrackX0()) / float64(settingsSliderCells-1))
	return clampIdx(int(frac*float64(n-1)+0.5), n)
}

// hueSliderIdxAt is settingsSliderIdxAt for the hue-shift row, hit-tested against the
// wider hueSliderCells track (#9). The track starts at the SAME settingsTrackX0() as the
// other sliders (aligned), so only the cell WIDTH differs; with 73 rungs on 73 cells the
// click column round-trips exactly to the rendered handle column.
func hueSliderIdxAt(x int) int {
	frac := clamp01(float64(x-settingsTrackX0()) / float64(hueSliderCells-1))
	return clampIdx(int(frac*float64(len(hueShiftSteps)-1)+0.5), len(hueShiftSteps))
}

// settingsApplySliderX sets the numeric knob `kind` from the mouse column x and returns
// the persist Cmd. When the resulting rung equals the current value it is a no-op (nil
// Cmd) — a natural debounce so a drag doesn't write to disk on every pixel (#4).
func (m Model) settingsApplySliderX(kind settingKind, x int) (Model, tea.Cmd) {
	switch kind {
	case setAnimSpeed:
		v := animSpeedSteps[settingsSliderIdxAt(x, len(animSpeedSteps))]
		if v == m.animSpeed {
			return m, nil
		}
		m.animSpeed = v
		m.settingsNotice = "saved ✓"
		return m, m.persistAnimSpeedCmd()
	case setBandWidth:
		// #8: the click column maps to the nearest SIGNED offset rung, which IS the source
		// of truth. No-op (nil Cmd) when the offset is unchanged.
		off := bandOffsetSteps[settingsSliderIdxAt(x, len(bandOffsetSteps))]
		if off == m.bandOff {
			return m, nil
		}
		m.bandOff = off
		m.settingsNotice = "saved ✓"
		return m, m.persistBandOffsetCmd()
	case setHueShift:
		// #9: the click column maps (via the wider hue track) to the nearest SIGNED degree
		// rung, which IS the source of truth. No-op (nil Cmd) when the shift is unchanged.
		deg := hueShiftSteps[hueSliderIdxAt(x)]
		if deg == m.hueShift {
			return m, nil
		}
		m.hueShift = deg
		m.settingsNotice = "saved ✓"
		return m, m.persistHueShiftCmd()
	case setWatchInterval:
		v := watchSteps[settingsSliderIdxAt(x, len(watchSteps))]
		if v == m.effectiveInterval() {
			return m, nil
		}
		m.watchInterval = v
		m.settingsNotice = "saved ✓"
		return m, m.persistWatchIntervalCmd()
	}
	return m, nil
}

// settingsView renders the bordered, self-documenting settings panel: one row per
// setting (label · value, the focused row highlighted with its help line) and a
// footer with the persistence indicator + key legend. It is drawn through
// composeScreen, so the real banner above it is the live preview.
func (m Model) settingsView() string {
	rows := settingsRows()
	if m.settingsIdx >= len(rows) {
		m.settingsIdx = len(rows) - 1
	}
	labelW := settingsLabelW()

	var lines []string
	lines = append(lines, panelTitleStyle.Render("Settings")+dimStyle.Render("  — every preference persists as your default"), "")
	for i, r := range rows {
		cursor := "  "
		label := labelStyle.Render(fmt.Sprintf("%-*s", labelW, r.label))
		val := valueStyle.Render(m.settingValue(r.kind))
		if i == m.settingsIdx {
			cursor = accentStyle.Render("▸ ")
			label = accentStyle.Render(fmt.Sprintf("%-*s", labelW, r.label))
		}
		lines = append(lines, cursor+label+"   "+val)
		if i == m.settingsIdx {
			lines = append(lines, "    "+dimStyle.Render(r.help))
		}
	}

	// Footer: persistence indicator (saved ✓ / reset ✓ / dirty dot) + key legend.
	indicator := dimStyle.Render("● unsaved")
	if m.settingsNotice != "" {
		indicator = okStyle.Render(m.settingsNotice)
	}
	legend := dimStyle.Render("↑/↓ move · ←/→ / -/+ / mouse adjust · enter toggle · R reset · esc/S close · ? help")
	lines = append(lines, "", indicator+"   "+legend)

	return panelBoxStyle.Render(strings.Join(lines, "\n"))
}

// prevFont returns the font BEFORE cur in the curated cycle, wrapping around — the
// mirror of nextFont, so the settings ←/→ keys walk the fonts both ways.
func prevFont(cur string) string {
	for i, f := range CuratedFonts {
		if f == cur {
			return CuratedFonts[(i-1+len(CuratedFonts))%len(CuratedFonts)]
		}
	}
	return CuratedFonts[len(CuratedFonts)-1]
}
