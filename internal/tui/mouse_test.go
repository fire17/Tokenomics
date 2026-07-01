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
}

// R1: in the recs menu, when the whole list FITS the wheel moves the SELECTION (like
// ↑/↓) and never scrolls (menuScroll stays 0).
func TestMouse_MenuWheel_FitMovesSelection(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 200, 60)
	if !m.menuFits() {
		t.Fatal("test precondition: the list should fit at 200x60")
	}
	down := tea.MouseWheelMsg{Button: tea.MouseWheelDown}
	up := tea.MouseWheelMsg{Button: tea.MouseWheelUp}

	before := m.menuIdx
	after := mustModel(m.Update(down))
	if after.menuIdx != before+1 {
		t.Errorf("fit: wheel-down should move selection %d→%d, got %d", before, before+1, after.menuIdx)
	}
	if after.menuScroll != 0 {
		t.Errorf("fit: menuScroll must stay 0, got %d", after.menuScroll)
	}
	back := mustModel(after.Update(up))
	if back.menuIdx != before {
		t.Errorf("fit: wheel-up should move selection back to %d, got %d", before, back.menuIdx)
	}
}

// R1: in the recs menu, when the list OVERFLOWS the wheel SCROLLS the view
// (menuScroll changes) and does NOT move the selection.
func TestMouse_MenuWheel_OverflowScrolls(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 100, 12)
	if m.menuFits() {
		t.Fatal("test precondition: the list should overflow at 100x12")
	}
	down := tea.MouseWheelMsg{Button: tea.MouseWheelDown}
	up := tea.MouseWheelMsg{Button: tea.MouseWheelUp}

	before := m.menuIdx
	scrolled := mustModel(m.Update(down))
	if scrolled.menuScroll <= m.menuScroll {
		t.Errorf("overflow: wheel-down should scroll the list: %d → %d", m.menuScroll, scrolled.menuScroll)
	}
	if scrolled.menuIdx != before {
		t.Errorf("overflow: wheel must not move the selection: %d → %d", before, scrolled.menuIdx)
	}
	back := mustModel(scrolled.Update(up))
	if back.menuScroll >= scrolled.menuScroll {
		t.Errorf("overflow: wheel-up should scroll back: %d → %d", scrolled.menuScroll, back.menuScroll)
	}
	// The offset never goes negative even with extra wheel-ups.
	for i := 0; i < 20; i++ {
		back = mustModel(back.Update(up))
	}
	if back.menuScroll != 0 {
		t.Errorf("overflow: menuScroll should clamp at 0, got %d", back.menuScroll)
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
