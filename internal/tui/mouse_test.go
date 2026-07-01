package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// #16: the mouse wheel scrolls the dashboard VIEW (its scrollable viewport) when the
// content is taller than the terminal, and never moves the selection in list views.
func TestMouse_WheelScrollsDashboardNotSelection(t *testing.T) {
	// A short terminal makes the dashboard body overflow → scrollable.
	m := sizeModel(NewModel(fixtureSnapshot(), true), 80, 12)
	down := tea.MouseWheelMsg{Button: tea.MouseWheelDown}
	up := tea.MouseWheelMsg{Button: tea.MouseWheelUp}

	y0 := m.vp.YOffset()
	scrolled := mustModel(m.Update(down))
	if scrolled.vp.YOffset() <= y0 {
		t.Errorf("wheel-down should scroll the dashboard viewport: %d → %d", y0, scrolled.vp.YOffset())
	}
	back := mustModel(scrolled.Update(up))
	if back.vp.YOffset() >= scrolled.vp.YOffset() {
		t.Errorf("wheel-up should scroll back up: %d → %d", scrolled.vp.YOffset(), back.vp.YOffset())
	}

	// In the MENU, the wheel must NOT move the selection.
	menu := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 80, 40)
	menu = press(menu, "j") // selection on row 1
	before := menu.menuIdx
	if after := mustModel(menu.Update(down)); after.menuIdx != before {
		t.Errorf("wheel must not move the menu selection: menuIdx %d → %d", before, after.menuIdx)
	}
}

// #16: mouse tracking is enabled ONLY in fullscreen, so inline mode leaves the mouse
// to the terminal (native click-drag text selection in scrollback).
func TestMouse_EnabledOnlyInFullscreen(t *testing.T) {
	full := sizeModel(NewModel(fixtureSnapshot(), true), 100, 40)
	if full.View().MouseMode != tea.MouseModeCellMotion {
		t.Errorf("fullscreen should enable mouse cell-motion, got %v", full.View().MouseMode)
	}
	inline := sizeModel(NewModel(fixtureSnapshot(), false), 100, 40)
	if inline.View().MouseMode != tea.MouseModeNone {
		t.Errorf("inline should not capture the mouse, got %v", inline.View().MouseMode)
	}
}
