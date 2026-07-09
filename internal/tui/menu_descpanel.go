package tui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"tokenomics/internal/core/snapshot"
)

// Recommendations-view redesign (#43 → R2/R3). In the menu the descriptions of the
// recs the user is assembling live in a color-tinted DETAILS SECTION split to the
// RIGHT of the list (left = list, right = details), instead of the redundant "·
// active/not present" row text (dropped in menuRow) and instead of the bottom NOTES
// region. The details section is responsive: it AUTO-SHOWS as the right side-split
// only when the terminal is wide enough (wideEnoughForSplit), and is HIDDEN ENTIRELY
// when too narrow — there is no bottom-notes fallback in the menu anymore. The 'd'
// key force-opens it (rendered full-width below the list when there is no room for a
// side-split) or force-closes it; esc closes it first. Its title names the FOCUSED
// rec (detailsTitle, R2), so wheel / j-k navigation retitles it live.

const (
	descPanelGap       = 2  // columns between the list and the panel
	descPanelMinPanelW = 34 // below this the panel would be too cramped → auto-hide
	descPanelMaxPanelW = 60 // a very wide terminal caps the panel so the list keeps room
)

// detailsVis is the menu details-section visibility mode (R3). detailsAuto follows
// the terminal width (side-split when wide, hidden when narrow); the two force modes
// are the manual overrides driven by the 'd' toggle and esc-close.
type detailsVis int

const (
	detailsAuto        detailsVis = iota // default: follow the width gate
	detailsForceOpen                     // 'd' opened it (full-width below the list when narrow)
	detailsForceClosed                   // 'd'/esc closed it (hidden regardless of width)
)

var (
	// descPanelBoxStyle is the right panel: a rounded border in the projection hue
	// over a subtle dark tint, so it reads as its own surface without shouting.
	descPanelBoxStyle = lipgloss.NewStyle().
				Border(lipgloss.RoundedBorder()).
				BorderForeground(colProjection).
				Background(lipgloss.Color("#181A26")).
				Padding(0, 1)
	descPanelTitleStyle = lipgloss.NewStyle().Bold(true).Foreground(colProjection)
)

// descPanelRecs is the set the right panel describes: the single FOCUSED (cursor)
// rec, so the panel retitles/rebodies live as the selection moves. With the recstate
// #11 redesign SPACE is a live active-toggle (there is no separate "selected to add"
// set), so the panel simply describes what the cursor is on.
func (m Model) descPanelRecs() []snapshot.CatalogEntry {
	if e, ok := m.focusedEntry(); ok {
		return []snapshot.CatalogEntry{e}
	}
	return nil
}

// descText is the description shown for a rec: its saved rationale, falling back to
// the formula, then the blurb (same precedence as the bottom notes).
func descText(e snapshot.CatalogEntry) string {
	for _, s := range []string{e.Rationale, e.Formula, e.Blurb} {
		if t := strings.TrimSpace(s); t != "" {
			return t
		}
	}
	return ""
}

// wideEnoughForSplit reports whether there is room beside the rec list for a readable
// side-split details panel. It is the single geometry gate shared by the width-based
// auto-show (detailsShown) and the panel width calc (descPanelDims), so both agree:
// false in any non-menu view, when there is no rec to describe, or when the leftover
// width beside the list is below descPanelMinPanelW (R3).
func (m Model) wideEnoughForSplit() bool {
	if m.view != viewMenu || len(m.descPanelRecs()) == 0 {
		return false
	}
	// Gate on the scope-LESS list (the layout a split renders — menuView drops the
	// row scope when the panel shows), so wide-but-scoped rows can't lock the panel out.
	avail := m.width - lipgloss.Width(m.menuViewScoped(false)) - descPanelGap
	return avail >= descPanelMinPanelW
}

// detailsShown reports whether the menu's details section is currently displayed.
// In detailsAuto it follows the width gate (wide → shown as a side-split, narrow →
// hidden entirely, no bottom fallback); the force modes override that outright (R3).
func (m Model) detailsShown() bool {
	if m.menuIdx < 0 {
		return false // the hidden sentinel slot: nothing selected → no details section
	}
	switch m.detailsVis {
	case detailsForceClosed:
		return false
	case detailsForceOpen:
		return true
	default:
		return m.wideEnoughForSplit()
	}
}

// descPanelDims returns the side-split panel width and whether a side-split fits at
// the current width. It shares wideEnoughForSplit's gate so the layout and the width
// calc never disagree; the width is capped so a very wide terminal keeps list room.
func (m Model) descPanelDims() (panelW int, ok bool) {
	if !m.wideEnoughForSplit() {
		return 0, false
	}
	avail := m.width - lipgloss.Width(m.menuView()) - descPanelGap
	if avail > descPanelMaxPanelW {
		avail = descPanelMaxPanelW
	}
	return avail, true
}

// descPanelView renders the right descriptions panel at exactly width×height: a
// tinted bordered box whose body is the described recs' titles (each tinted its
// projection color, matching the Projection panel's factor colors) and wrapped
// descriptions, clipped to fit the height.
func (m Model) descPanelView(width, height int) string {
	recs := m.descPanelRecs()
	inner := width - 4 // rounded border (2) + horizontal padding (2)
	if inner < 8 {
		inner = 8
	}

	var b strings.Builder
	b.WriteString(descPanelTitleStyle.Render(m.detailsTitle()) + "\n")
	for i, e := range recs {
		name := lipgloss.NewStyle().Bold(true).Foreground(projFactorColor(i)).Render(e.Title)
		mult := dimStyle.Render(" ×" + fmtMult(e.EffectiveMult()))
		b.WriteString("\n" + name + mult + "\n")
		if why := descText(e); why != "" {
			b.WriteString(valueStyle.Width(inner).Render(why) + "\n")
		}
	}

	body := clipToHeight(strings.TrimRight(b.String(), "\n"), height-2)
	return descPanelBoxStyle.Width(width).Height(height).Render(body)
}

// detailsTitle is the details section's heading: the FOCUSED rec's name (its Title
// IS the short form — there is no separate ShortName) plus " · Details", so wheel /
// j-k navigation retitles the section live (R2). Falls back to a bare "Details" when
// nothing is focused (e.g. an empty catalog).
func (m Model) detailsTitle() string {
	if e, ok := m.focusedEntry(); ok {
		return e.Title + " · Details"
	}
	return "Details"
}

// clipToHeight truncates s to at most n lines (n<=0 → empty), so panel content never
// overflows its fixed-height box and pushes the pinned bottom cluster off screen.
func clipToHeight(s string, n int) string {
	if n <= 0 {
		return ""
	}
	lines := strings.Split(s, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, "\n")
}

// menuBodyView is the menu's body (R1/R3). The list is first scrolled by menuScroll
// (a no-op while it fits). Then, depending on the details section's visibility:
//   - not shown → the scrolled list alone;
//   - shown and wide enough → the list with the details panel joined to its RIGHT at
//     the (scrolled) list's height, so both clip together under composeScreen;
//   - shown but too narrow (a forced-open on a narrow terminal) → the details panel
//     rendered FULL-WIDTH stacked below the list, height-bounded so the list stays
//     visible (there is no room for a side-split).
func (m Model) menuBodyView() string {
	list := m.menuListScrolled()
	if !m.detailsShown() {
		return list
	}
	if panelW, ok := m.descPanelDims(); ok {
		panel := m.descPanelView(panelW, lipgloss.Height(list))
		return lipgloss.JoinHorizontal(lipgloss.Top, list, strings.Repeat(" ", descPanelGap), panel)
	}
	// Shown but narrow ⇒ forceOpen on a narrow term: full-width panel below the list,
	// bounded so the list keeps its rows (composeScreen clips any remaining overflow).
	panelH := m.menuBodyRows() - lipgloss.Height(list)
	if panelH < 4 {
		panelH = 4
	}
	panel := m.descPanelView(m.width, panelH)
	return lipgloss.JoinVertical(lipgloss.Left, list, panel)
}

// menuListScrolled returns the rec list with menuScroll applied: while the list fits
// (menuFits) it is returned whole; when it overflows the top menuScroll lines are
// sliced off so the visible window scrolls (R1).
func (m Model) menuListScrolled() string {
	list := m.menuView()
	if m.menuFits() {
		return list
	}
	lines := strings.Split(list, "\n")
	off := m.menuScroll
	if off < 0 {
		off = 0
	}
	if off > len(lines) {
		off = len(lines)
	}
	return strings.Join(lines[off:], "\n")
}

// menuBodyRows is how many rows the menu's list body gets on screen: the terminal
// height minus the pinned bottom cluster minus the header. It reproduces exactly
// composeScreen's clip math (via the shared bottomClusterView), so menuFits agrees
// with what actually renders (R1).
func (m Model) menuBodyRows() int {
	availTop := m.height - lipgloss.Height(m.bottomClusterView())
	rows := availTop - lipgloss.Height(m.headerView())
	if rows < 1 {
		rows = 1
	}
	return rows
}

// menuFits reports whether the whole rendered rec list fits in the visible body rows
// (so the wheel should move the selection rather than scroll). It measures the
// RENDERED list height (header + per-category headers + rows), not len(Catalog) (R1).
func (m Model) menuFits() bool {
	return lipgloss.Height(m.menuView()) <= m.menuBodyRows()
}

// menuMaxScroll is the furthest the list can scroll (0 when it fits) (R1).
func (m Model) menuMaxScroll() int {
	if mx := lipgloss.Height(m.menuView()) - m.menuBodyRows(); mx > 0 {
		return mx
	}
	return 0
}

// clampMenuScroll pins menuScroll into [0, menuMaxScroll()]; because menuMaxScroll is
// 0 whenever the list fits, this also snaps the offset back to the top on fit / resize (R1).
func (m *Model) clampMenuScroll() {
	if mx := m.menuMaxScroll(); m.menuScroll > mx {
		m.menuScroll = mx
	}
	if m.menuScroll < 0 {
		m.menuScroll = 0
	}
}

// menuSelectedLine is the rendered-list line index of the highlighted row (the one
// carrying the ▶ cursor), or -1 when none is found — used to keep the selection in
// view while scrolling an overflowing list (R1).
func (m Model) menuSelectedLine() int {
	for i, ln := range strings.Split(m.menuView(), "\n") {
		if strings.Contains(ansi.Strip(ln), "▶") {
			return i
		}
	}
	return -1
}

// nudgeMenuScroll keeps the selected row visible after a keyboard move: it snaps the
// scroll to the top when the list fits, otherwise scrolls just enough to bring the
// selected line into the visible window, then clamps (R1). Same menuScroll field —
// no extra state.
func (m *Model) nudgeMenuScroll() {
	if m.menuFits() {
		m.menuScroll = 0
		return
	}
	sel := m.menuSelectedLine()
	if sel >= 0 {
		rows := m.menuBodyRows()
		if sel < m.menuScroll {
			m.menuScroll = sel
		} else if sel >= m.menuScroll+rows {
			m.menuScroll = sel - rows + 1
		}
	}
	m.clampMenuScroll()
}

// menuWheel handles a mouse-wheel event in the recs menu (R1): when the whole list
// fits it moves the SELECTION (like ↑/↓, clamped); when the list overflows it SCROLLS
// the view by one line, clamped to [0, menuMaxScroll()].
func (m Model) menuWheel(msg tea.MouseWheelMsg) Model {
	up := msg.Button == tea.MouseWheelUp
	if m.menuFits() {
		m.menuScroll = 0
		if up {
			if m.menuIdx > 0 {
				m.menuIdx--
			}
		} else if m.menuIdx < len(m.snap.Catalog)-1 {
			m.menuIdx++
		}
		return m
	}
	if up {
		m.menuScroll--
	} else {
		m.menuScroll++
	}
	m.clampMenuScroll()
	return m
}

// menuListY0 is the terminal Y of the recs list's FIRST line (the "Recommendations
// — biggest savings first" title). composeScreen pins the optional reload banner +
// header above the menu body, which is unboxed, so the body starts right after them.
func (m Model) menuListY0() int {
	y := 0
	if m.showReloadBanner {
		y += lipgloss.Height(m.reloadBannerView())
	}
	y += lipgloss.Height(m.headerView())
	return y
}

// menuRecLines mirrors menuView's line layout: it returns the catalog index rendered
// on each list line, or -1 for the title / hint / blank / category-header lines. The
// grouped, header'd layout is identical in reorder mode (no condensing), so the same
// walk applies. Used to hit-test a mouse Y back to a rec row.
func (m Model) menuRecLines() []int {
	out := []int{-1, -1} // line 0 = title, line 1 = hint/reorder line
	if len(m.snap.Catalog) == 0 {
		return append(out, -1, -1) // blank + "(catalog empty)"
	}
	lastCat := ""
	for i, e := range m.snap.Catalog {
		if e.Category != lastCat {
			out = append(out, -1, -1) // the leading blank line + the category-header line
			lastCat = e.Category
		}
		out = append(out, i) // the rec row
	}
	return out
}

// menuRowAt maps a mouse Y to the catalog index of the rec row under it (ok=false
// when the Y misses a rec — a title/hint/header/blank line or off the list). It
// accounts for the header offset and the current scroll.
func (m Model) menuRowAt(y int) (int, bool) {
	line := y - m.menuListY0() + m.menuScroll
	recs := m.menuRecLines()
	if line >= 0 && line < len(recs) && recs[line] >= 0 {
		return recs[line], true
	}
	return 0, false
}
