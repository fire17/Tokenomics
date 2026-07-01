package tui

import (
	"fmt"
	"math"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/gradient"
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
	setStatusMode
	setTips
	setWatchInterval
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
		{setStatusMode, "Status line", "Bottom line: next-action / live value / clock+context"},
		{setTips, "Tips", "Rotating tips line in the bottom cluster (T = next tip)"},
		{setWatchInterval, "Refresh every", "How often watch mode (w) reloads data"},
		{setReset, "Reset all", "Restore every setting to its default"},
	}
}

// ---- value ladders for the numeric knobs (preset steps, #52 MVP) ----

// animSpeedSteps is the clamped ~0.25×–4× ladder the anim-speed knob walks.
var animSpeedSteps = []float64{0.25, 0.5, 0.75, 1.0, 1.5, 2.0, 3.0, 4.0}

// bandWidthSteps is the clamped ~0.03–0.6 ladder the band-width knob walks (the
// gradient default 1/6 is one of the rungs).
var bandWidthSteps = []float64{0.03, 1.0 / 12.0, gradient.NarrowBandWidth, 0.25, 1.0 / 3.0, 0.45, 0.6}

// watchSteps is the refresh-interval ladder.
var watchSteps = []time.Duration{2 * time.Second, 5 * time.Second, 10 * time.Second, 30 * time.Second, 60 * time.Second}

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

// toggleSettings opens the settings screen (remembering the current view so esc/S
// returns to it) or closes it. Clear once because the panel geometry differs.
func (m Model) toggleSettings() (tea.Model, tea.Cmd) {
	if m.view == viewSettings {
		m.view = m.prevView
		return m, tea.ClearScreen
	}
	m.prevView = m.view
	m.view = viewSettings
	m.settingsIdx = 0
	m.settingsNotice = ""
	return m, tea.ClearScreen
}

// updateSettings handles key input while the settings screen is focused: up/down
// moves the cursor, left/right (or -/+) adjusts the focused knob, enter toggles or
// cycles it, R resets everything, and esc closes back to the previous view.
func (m Model) updateSettings(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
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
		i := clampIdx(nearestFloatIdx(bandWidthSteps, m.effectiveBandWidth())+dir, len(bandWidthSteps))
		m.bandWidth = bandWidthSteps[i]
		return m, m.persistBandWidthCmd()
	case setStatusMode:
		n := int(statusModeCount)
		return m.setStatusMode(statusMode(((int(m.statusMode)+dir)%n + n) % n))
	case setTips:
		return m.toggleTipsDisabled()
	case setWatchInterval:
		i := clampIdx(nearestDurIdx(watchSteps, m.effectiveInterval())+dir, len(watchSteps))
		m.watchInterval = watchSteps[i]
		return m, m.persistWatchIntervalCmd()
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
	m.animFrame = 0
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
	m.animFrame = 0
	m.animSpeed = 1.0
	m.bandWidth = gradient.NarrowBandWidth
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
		m.persistBandWidthCmd(),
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

func (m Model) persistBandWidthCmd() tea.Cmd {
	save := m.saveBandWidth
	if save == nil {
		return nil
	}
	v := m.bandWidth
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
		s := fmt.Sprintf("%.2f×", v)
		if !m.bannerColorMode.animated() {
			s += dimStyle.Render("  (static mode)")
		}
		return s
	case setBandWidth:
		return bandWidthBar(m.effectiveBandWidth())
	case setStatusMode:
		return statusModeName(m.statusMode)
	case setTips:
		if m.tipsDisabled {
			return "hidden"
		}
		return "shown"
	case setWatchInterval:
		return m.effectiveInterval().String()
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

// bandWidthBar renders the band width as narrow ◂——●——▸ wide over the ladder range,
// so the relative spread reads at a glance.
func bandWidthBar(w float64) string {
	const cells = 12
	lo, hi := bandWidthSteps[0], bandWidthSteps[len(bandWidthSteps)-1]
	frac := (w - lo) / (hi - lo)
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	pos := int(frac*float64(cells-1) + 0.5)
	var b strings.Builder
	for i := 0; i < cells; i++ {
		if i == pos {
			b.WriteString("●")
		} else {
			b.WriteString("─")
		}
	}
	return dimStyle.Render("narrow ") + accentStyle.Render(b.String()) + dimStyle.Render(" wide")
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
	labelW := 0
	for _, r := range rows {
		if n := lipgloss.Width(r.label); n > labelW {
			labelW = n
		}
	}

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
	legend := dimStyle.Render("↑/↓ move · ←/→ or -/+ adjust · enter toggle · R reset · esc/S close · ? help")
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
