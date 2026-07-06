package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

// keyBinding is one row of the help overlay: the key(s) and what they do in the
// current view.
type keyBinding struct{ keys, desc string }

// bindingGroup is a titled cluster of keybindings in the help overlay (#48), so the
// keys read as logical groups (banner / session / help) rather than one flat list.
type bindingGroup struct {
	name string
	keys []keyBinding
}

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
	case viewSettings:
		return "settings"
	case viewAuthoring:
		return "author a recommendation"
	case viewFriends:
		return "friends list"
	default:
		return "dashboard"
	}
}

// globalGroups are the always-available keys (handled before per-view dispatch),
// organized into logical groups for the help overlay (#48): banner appearance,
// session/data toggles, and help/quit.
func globalGroups() []bindingGroup {
	return []bindingGroup{
		{"banner", []keyBinding{
			{"f", "cycle banner font"},
			{"i", "toggle banner ï (Tokenomics ↔ Tokenomïcs)"},
			{"t", "cycle banner prefix glyph"},
			{"C", "cycle banner colors: static · dynamic · scroll · hue-cycle · pulse · wave"},
		}},
		{"session & data", []keyBinding{
			{"w", "toggle watch (live refresh)"},
			{".", "cycle bottom status line (action / value / context)"},
			{"T", "next tip (rotate the tips line)"},
			{"H", "hide / show the tips line"},
			{"ctrl+r", "toggle dev-mode auto-reload (re-exec on rebuild)"},
			{"M", "messages — notification center (unread threads)"},
			{"P", "friends — peer list with request/friend/blocked state"},
		}},
		{"settings", []keyBinding{
			{"S / ,", "open the settings screen (all persisted prefs)"},
			{"←/→ · -/+ · mouse", "in settings: click/drag a slider or adjust with keys"},
		}},
		{"mouse (fullscreen only)", []keyBinding{
			{"wheel", "scroll the dashboard / move-or-scroll the recs list"},
			{"click / drag", "in settings: set a slider row; toggle a bool/enum row"},
		}},
		{"help & quit", []keyBinding{
			{"?", "toggle this help"},
			{"q / ctrl+c", "quit"},
		}},
		// #12 / Q-4: an always-visible NAVIGATION group listing the primary drill-down
		// actions, so 'c' compare / 'r' rating / 'm' recs are discoverable from ANY view.
		// 'c' and 'r' fire on both landing views — the dashboard AND the recs menu (the
		// default landing, dev.go); 'm' opens the recs menu from the dashboard. They are
		// per-view (not truly global) keys, hence the explicit "(dashboard & recs menu)".
		{"navigation (dashboard & recs menu)", []keyBinding{
			{"c", "compare side by side (dashboard & recs menu)"},
			{"r", "rating drill-down (dashboard & recs menu)"},
			{"m / enter", "open recommendations (from dashboard)"},
		}},
	}
}

// globalBindings is the flat list of the global keys (the groups concatenated) —
// kept for callers/tests that want the whole set without the grouping.
func globalBindings() []keyBinding {
	var out []keyBinding
	for _, g := range globalGroups() {
		out = append(out, g.keys...)
	}
	return out
}

// viewBindings returns the per-view keybindings for the help overlay. Vim motions
// (j/k, g/G, h/l) are listed alongside the arrow keys they mirror so the overlay
// documents the consistent motion scheme.
func (m Model) viewBindings() []keyBinding {
	switch m.view {
	case viewMenu:
		return []keyBinding{
			{"j / k · ↓/↑", "move selection"},
			{"wheel", "move selection (list fits) / scroll (list overflows)"},
			{"g / G", "first / last"},
			{"space", "select to add (projection)"},
			{"o", "reorder (drag) the selected rec; o/enter commit, esc cancel"},
			{"a", "author a new recommendation"},
			{"d", "toggle details section (force-open even when narrow)"},
			{"enter / l / →", "open recommendation"},
			{"esc", "close details, then back to dashboard"},
			{"b / h / ←", "back to dashboard"},
		}
	case viewDetail:
		return []keyBinding{
			{"j / k · ↓/↑", "move action"},
			{"enter / l / →", "run action (mock)"},
			{"esc / b / h / ←", "back to menu"},
		}
	case viewAction:
		return []keyBinding{
			{"esc / b / h / ← / enter", "back to detail"},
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
			{"esc / b / h / ←", "back to dashboard"},
		}
	case viewSettings:
		return []keyBinding{
			{"j / k · ↓/↑", "move between settings"},
			{"h / l · ←/→ · -/+", "adjust the focused setting"},
			{"mouse", "click/drag a slider; click a bool/enum row to toggle/cycle"},
			{"enter / space", "toggle / cycle the focused setting"},
			{"Release notes", "enter opens the scrollable notes (j/k · wheel · esc back)"},
			{"R", "reset all to defaults"},
			{"esc / S", "close settings"},
		}
	case viewAuthoring:
		return []keyBinding{
			{"tab / shift+tab", "move between fields"},
			{"enter", "newline (in a text area)"},
			{"backspace", "delete a character"},
			{"ctrl+s", "save the recommendation"},
			{"esc", "cancel (nothing saved)"},
		}
	case viewMessages:
		return []keyBinding{
			{"j / k · ↓/↑", "move between threads"},
			{"enter / l / →", "open thread (marks it read)"},
			{"n", "new message to your admin"},
			{"F", "send feedback (rating + experience)"},
			{"r", "refresh the inbox now"},
			{"esc / b / M", "back"},
		}
	case viewThread:
		return []keyBinding{
			{"c / n", "compose a reply in this thread"},
			{"F", "send feedback (rating + experience)"},
			{"esc / b", "back to messages"},
		}
	case viewFriends:
		return []keyBinding{
			{"j / k · ↓/↑", "move between friends"},
			{"r", "refresh the friend list now"},
			{"esc / b / P", "back"},
		}
	default: // dashboard
		return []keyBinding{
			{"j / k · ↓/↑", "scroll"},
			{"g / G", "top / bottom"},
			{"enter / m / l / →", "open recommendations"},
			{"c", "compare side by side"},
			{"r", "rating drill-down"},
			{"n / N", "jump to next / prev actionable"},
			{"x", "toggle insights panels"},
			{"y", "yank / export summary"},
			{"/", "spotlight (model filter)"},
			{"wheel", "scroll"},
			{"esc", "quit"},
		}
	}
}

// helpView renders the '?' help overlay: a bordered modal listing the current
// view's keybindings plus the always-available global keys, with vim motions
// documented alongside the arrows (VAL-HELP-001).
// helpLines builds the full help-overlay content as individual lines (so it can be
// scrolled, #48): the current view's keys followed by the global keys GROUPED by
// purpose. #12: the '?' overlay is KEYBINDINGS ONLY now — the full release notes moved
// to a dedicated scrollable section inside the Settings screen (settings.go), so keys
// are never buried under a wall of notes.
func (m Model) helpLines() []string {
	out := []string{panelTitleStyle.Render("Help — keybindings"), ""}

	out = append(out, labelStyle.Render("this view — "+viewName(m.view)))
	for _, kb := range m.viewBindings() {
		out = append(out, helpRow(kb))
	}
	for _, g := range globalGroups() {
		out = append(out, "", labelStyle.Render(g.name))
		for _, kb := range g.keys {
			out = append(out, helpRow(kb))
		}
	}
	return out
}

// helpInnerH is the scroll-window height for the help overlay: the terminal height
// minus the header, the pinned footer+status, the box border, and the hint line.
func (m Model) helpInnerH() int {
	h := m.height - lipgloss.Height(m.headerView()) - 2 /*footer+status*/ - 2 /*border*/ - 2 /*hint+margin*/
	if h < 6 {
		h = 6
	}
	return h
}

// helpMaxScroll is the furthest the overlay can scroll (0 when it all fits).
func (m Model) helpMaxScroll() int {
	if mx := len(m.helpLines()) - m.helpInnerH(); mx > 0 {
		return mx
	}
	return 0
}

// helpView renders the '?' help overlay: the grouped keybindings (keys only, #12),
// clipped to a window at m.helpScroll with ▲/▼ indicators when it overflows a short
// terminal (VAL-HELP-001, #48). Release notes live in Settings now (settings.go).
func (m Model) helpView() string {
	lines := m.helpLines()
	innerH := m.helpInnerH()
	off := m.helpScroll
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

	hint := dimStyle.Render("press esc or ? to close")
	if len(lines) > innerH {
		up, down := " ", " "
		if off > 0 {
			up = "▲"
		}
		if end < len(lines) {
			down = "▼"
		}
		hint = accentStyle.Render(up+down) + dimStyle.Render(" j/k scroll · press esc or ? to close")
	}
	return panelBoxStyle.Render(strings.Join(lines[off:end], "\n") + "\n\n" + hint)
}

// helpRow formats one keybinding line: the key column in accent, the description
// in the value color.
func helpRow(kb keyBinding) string {
	return accentStyle.Render(fmt.Sprintf("%-18s", kb.keys)) + " " + valueStyle.Render(kb.desc)
}
