package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// yOfRec returns the terminal Y of rec index i in the current menu render, using the
// same geometry (menuListY0 + line - scroll) the code hit-tests mouse clicks with.
func yOfRec(m Model, i int) int {
	for line, r := range m.menuRecLines() {
		if r == i {
			return m.menuListY0() + line - m.menuScroll
		}
	}
	return -1
}

// TestMenu_MouseDragReorder drives the mouse drag-reorder end-to-end: a press on a
// rec grabs it (enters reorder mode), motion moves the held rec to the row under the
// cursor, and release commits the new order — the mouse twin of the keyboard 'r' flow.
func TestMenu_MouseDragReorder(t *testing.T) {
	m := sizeModel(press(NewModel(menuFixtureSnapshot(), true), "m"), 170, 60)
	if !m.ready || m.view != viewMenu {
		t.Fatalf("expected a ready menu view (ready=%v view=%v)", m.ready, m.view)
	}
	if n := len(m.snap.Catalog); n < 3 {
		t.Fatalf("need >=3 recs, got %d", n)
	}
	grabbedID := m.snap.Catalog[0].ID

	// Press on the top rec (index 0) → grab + enter mouse reorder.
	m = mustModel(m.Update(tea.MouseClickMsg{X: 4, Y: yOfRec(m, 0), Button: tea.MouseLeft}))
	if !m.reordering || !m.mouseReorder {
		t.Fatalf("mouse press should enter mouse reorder (reordering=%v mouseReorder=%v)", m.reordering, m.mouseReorder)
	}
	if m.menuIdx != 0 {
		t.Fatalf("grab should select rec 0, got %d", m.menuIdx)
	}

	// In reorder mode the list is flat; drag down to index 2's row.
	m = mustModel(m.Update(tea.MouseMotionMsg{X: 4, Y: yOfRec(m, 2), Button: tea.MouseLeft}))
	if m.menuIdx != 2 {
		t.Fatalf("drag should move the held rec to index 2, got %d", m.menuIdx)
	}
	if m.snap.Catalog[2].ID != grabbedID {
		t.Errorf("grabbed rec %q should now be at index 2, got %q", grabbedID, m.snap.Catalog[2].ID)
	}

	// Release → commit + exit reorder mode; the rec stays at its dropped position.
	m = mustModel(m.Update(tea.MouseReleaseMsg{X: 4, Y: yOfRec(m, 2), Button: tea.MouseLeft}))
	if m.reordering || m.mouseReorder {
		t.Errorf("release should commit and exit reorder (reordering=%v mouseReorder=%v)", m.reordering, m.mouseReorder)
	}
	if m.snap.Catalog[2].ID != grabbedID {
		t.Errorf("after commit the rec should stay at index 2, got %q", m.snap.Catalog[2].ID)
	}
}
