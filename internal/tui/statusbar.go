package tui

import (
	"fmt"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/snapshot"
)

// statusBarStyle is the persistent bottom bar: a subtle full-width band that
// carries contextual detail about whatever item is currently focused.
var (
	statusBarStyle = lipgloss.NewStyle().
			Foreground(lipgloss.Color("#E6E8F0")).
			Background(colBorder)
	statusBarKeyStyle = lipgloss.NewStyle().
				Foreground(colAccent).
				Background(colBorder).
				Bold(true)
)

// fmtMult formats a tokenomics multiplier compactly: trailing zeros trimmed but
// always at least one decimal (so ×40 reads as "40.0", while 3.36 stays "3.36").
func fmtMult(v float64) string {
	s := strconv.FormatFloat(v, 'f', 2, 64)
	s = strings.TrimRight(s, "0")
	s = strings.TrimRight(s, ".")
	if !strings.Contains(s, ".") {
		s += ".0"
	}
	return s
}

// focusedEntry returns the catalog entry the current view has focused/selected —
// the menu/detail/action cursor, or the comparison view's selected row — so the
// status bar can describe exactly what the user is looking at. The dashboard has
// no per-item focus, so it reports ok=false and the bar shows a summary instead.
func (m Model) focusedEntry() (snapshot.CatalogEntry, bool) {
	if len(m.snap.Catalog) == 0 {
		return snapshot.CatalogEntry{}, false
	}
	idx := -1
	switch m.view {
	case viewMenu, viewDetail, viewAction:
		idx = m.menuIdx
	case viewCompare:
		idx = m.compareRow
	default:
		return snapshot.CatalogEntry{}, false
	}
	if idx < 0 || idx >= len(m.snap.Catalog) {
		return snapshot.CatalogEntry{}, false
	}
	return m.snap.Catalog[idx], true
}

// statusBarView renders the persistent bottom status bar. For a focused
// recommendation it surfaces the saved economics — effective multiplier,
// confidence, and the rationale (falling back to the formula) — so selecting a
// different item updates the bar to that item's "why". On the dashboard (no
// focused item) it shows a one-line summary. The line is always a single row,
// truncated to the terminal width so it never wraps or overflows.
func (m Model) statusBarView() string {
	w := m.width
	if w <= 0 {
		w = 80
	}

	var label, body string
	if e, ok := m.focusedEntry(); ok {
		conf := e.Confidence
		if conf == "" {
			conf = "—"
		}
		why := strings.TrimSpace(e.Rationale)
		if why == "" {
			why = strings.TrimSpace(e.Formula)
		}
		label = " " + e.Title + " "
		body = fmt.Sprintf("×%s · conf %s", fmtMult(e.EffectiveMult()), conf)
		if pot := potentialSavingsUSD(m.snap, e.EffectiveMult()); pot > 0 {
			body += " · ≈" + fmtUSD(pot) + "/mo (est)"
		}
		if why != "" {
			body += " · " + why
		}
	} else {
		grade := m.snap.Rating.Grade
		if grade == "" {
			grade = "N/A"
		}
		label = " tokenomics "
		body = fmt.Sprintf("rating %s · overall ×%s · %d recommendations · press m for details",
			grade, fmtMult(m.snap.Rating.TokenomicsMultiplier), len(m.snap.Catalog))
	}

	// Keep the label intact and cut the body to the remaining width, then pad the
	// band to full width so the background spans the whole row.
	labelRunes := len([]rune(label))
	room := w - labelRunes - 1
	if room < 0 {
		room = 0
	}
	rest := " " + truncate(body, room)
	if pad := w - labelRunes - len([]rune(rest)); pad > 0 {
		rest += strings.Repeat(" ", pad)
	}
	return statusBarKeyStyle.Render(label) + statusBarStyle.Render(rest)
}
