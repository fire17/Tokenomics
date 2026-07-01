package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/snapshot"
)

// Recommendations-view redesign (#43). In the menu the descriptions of the recs the
// user is assembling live in a color-tinted panel SPLIT to the RIGHT of the list
// (left = list, right = descriptions), instead of the redundant "· active/not
// present" row text (dropped in menuRow) and instead of the bottom NOTES region.
// The split is responsive: it fills the leftover width, AUTO-HIDES when the terminal
// is too narrow for a readable panel, and is manually toggleable with 'p'. When it
// is visible it SUPERSEDES the bottom notes in the menu (composeScreen suppresses
// them); when hidden (narrow / toggled off) the bottom notes return.

const (
	descPanelGap       = 2  // columns between the list and the panel
	descPanelMinPanelW = 34 // below this the panel would be too cramped → auto-hide
	descPanelMaxPanelW = 60 // a very wide terminal caps the panel so the list keeps room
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
	descPanelHintStyle  = lipgloss.NewStyle().Foreground(colDim).Italic(true)
)

// descPanelRecs is the set the right panel describes: the space-SELECTED recs (in
// catalog order) when there are any — the what-if set the user is assembling — else
// the single FOCUSED (cursor) rec, so the panel is useful while browsing too.
func (m Model) descPanelRecs() []snapshot.CatalogEntry {
	var sel []snapshot.CatalogEntry
	for _, e := range m.snap.Catalog {
		if m.selected[e.ID] {
			sel = append(sel, e)
		}
	}
	if len(sel) > 0 {
		return sel
	}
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

// descPanelDims returns the panel width and whether the panel should render at the
// current width. It is the single gate for BOTH the split layout and the bottom-
// notes suppression: false in any non-menu view, when the user toggled it off
// (descPanelHidden), or when the leftover width beside the list is too small for a
// readable panel (AUTO-HIDE on narrow terminals / resize).
func (m Model) descPanelDims() (panelW int, ok bool) {
	if m.view != viewMenu || m.descPanelHidden || len(m.descPanelRecs()) == 0 {
		return 0, false
	}
	listW := lipgloss.Width(m.menuView())
	avail := m.width - listW - descPanelGap
	if avail < descPanelMinPanelW {
		return 0, false // not wide enough → auto-hide
	}
	if avail > descPanelMaxPanelW {
		avail = descPanelMaxPanelW
	}
	return avail, true
}

// descPanelVisible reports whether the right descriptions panel is currently shown.
func (m Model) descPanelVisible() bool {
	_, ok := m.descPanelDims()
	return ok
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
	if m.anySelected() {
		b.WriteString(descPanelTitleStyle.Render("Selected to add — descriptions") + "\n")
	} else {
		b.WriteString(descPanelTitleStyle.Render("Recommendation") + "\n")
	}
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

// anySelected reports whether any catalog rec is space-selected (drives the panel
// heading: "Selected …" vs a single focused "Recommendation").
func (m Model) anySelected() bool {
	for _, e := range m.snap.Catalog {
		if m.selected[e.ID] {
			return true
		}
	}
	return false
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

// menuBodyView is the menu's body: the rec list alone, or — when the descriptions
// panel is visible — the list with the panel joined to its RIGHT at the list's
// height, so both clip together under composeScreen when the terminal is short
// (dynamic on height). The panel width fills the leftover columns (capped).
func (m Model) menuBodyView() string {
	list := m.menuView()
	panelW, ok := m.descPanelDims()
	if !ok {
		return list
	}
	panel := m.descPanelView(panelW, lipgloss.Height(list))
	return lipgloss.JoinHorizontal(lipgloss.Top, list, strings.Repeat(" ", descPanelGap), panel)
}
