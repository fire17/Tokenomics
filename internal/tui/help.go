package tui

import (
	"fmt"
	"strings"
)

// keyBinding is one row of the help overlay: the key(s) and what they do in the
// current view.
type keyBinding struct{ keys, desc string }

// viewName is the human label for a view, shown in the help overlay header.
func viewName(v viewState) string {
	switch v {
	case viewMenu:
		return "recommendations menu"
	case viewDetail:
		return "recommendation detail"
	case viewAction:
		return "action text"
	case viewCompare:
		return "compare (side by side)"
	case viewRating:
		return "rating drill-down"
	default:
		return "dashboard"
	}
}

// globalBindings are the keys that work from every view (handled before per-view
// dispatch): font cycle, help, watch toggle, and quit.
func globalBindings() []keyBinding {
	return []keyBinding{
		{"f", "cycle banner font"},
		{"i", "toggle banner ï (Tokenomics ↔ Tokenomïcs)"},
		{"t", "cycle banner prefix glyph"},
		{"C", "cycle banner colors: static · dynamic · scroll · hue-cycle · pulse · wave"},
		{"w", "toggle watch (live refresh)"},
		{".", "cycle bottom status line (action / value / context)"},
		{"ctrl+r", "toggle dev-mode auto-reload (re-exec on rebuild)"},
		{"?", "toggle this help"},
		{"q / ctrl+c", "quit"},
	}
}

// viewBindings returns the per-view keybindings for the help overlay. Vim motions
// (j/k, g/G, h/l) are listed alongside the arrow keys they mirror so the overlay
// documents the consistent motion scheme.
func (m Model) viewBindings() []keyBinding {
	switch m.view {
	case viewMenu:
		return []keyBinding{
			{"j / k · ↓/↑", "move selection"},
			{"g / G", "first / last"},
			{"space", "select to add (projection)"},
			{"p", "toggle descriptions panel"},
			{"s", "submit selected (mock)"},
			{"enter / l / →", "open recommendation"},
			{"esc / b / h / ←", "back to dashboard"},
		}
	case viewDetail:
		return []keyBinding{
			{"j / k · ↓/↑", "move action"},
			{"enter / l / →", "run action (mock)"},
			{"esc / b / h / ←", "back to menu"},
		}
	case viewAction:
		return []keyBinding{
			{"esc / b / enter", "back to detail"},
		}
	case viewCompare:
		return []keyBinding{
			{"h / l · ←/→", "focus column"},
			{"j / k · ↓/↑", "move recommendation"},
			{"g / G", "first / last"},
			{"space / enter", "toggle in mock column"},
			{"a", "add mock column"},
			{"A", "add all-on (max) column"},
			{"d / x", "remove mock column"},
			{"esc / b", "back to dashboard"},
		}
	case viewRating:
		return []keyBinding{
			{"esc / b", "back to dashboard"},
		}
	default: // dashboard
		return []keyBinding{
			{"j / k · ↓/↑", "scroll"},
			{"g / G", "top / bottom"},
			{"enter / m / l / →", "open recommendations"},
			{"c", "compare side by side"},
			{"r", "rating drill-down"},
			{"esc", "quit"},
		}
	}
}

// helpView renders the '?' help overlay: a bordered modal listing the current
// view's keybindings plus the always-available global keys, with vim motions
// documented alongside the arrows (VAL-HELP-001).
func (m Model) helpView() string {
	var b strings.Builder
	b.WriteString(panelTitleStyle.Render("Help — keybindings") + "\n")
	b.WriteString(dimStyle.Render("view: "+viewName(m.view)) + "\n\n")

	for _, kb := range m.viewBindings() {
		b.WriteString(helpRow(kb) + "\n")
	}
	b.WriteString("\n" + labelStyle.Render("global") + "\n")
	for _, kb := range globalBindings() {
		b.WriteString(helpRow(kb) + "\n")
	}
	b.WriteString("\n" + dimStyle.Render("press esc or ? to close"))
	return panelBoxStyle.Render(b.String())
}

// helpRow formats one keybinding line: the key column in accent, the description
// in the value color.
func helpRow(kb keyBinding) string {
	return accentStyle.Render(fmt.Sprintf("%-18s", kb.keys)) + " " + valueStyle.Render(kb.desc)
}
