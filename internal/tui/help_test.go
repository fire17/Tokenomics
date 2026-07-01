package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// key builds a KeyPressMsg for a single-rune key, matching how the model reads
// msg.String() for per-view dispatch.
func key(r rune) tea.KeyPressMsg { return tea.KeyPressMsg{Code: r, Text: string(r)} }

// VAL-HELP-001: '?' toggles a modal help overlay from any view, esc closes it,
// and while open all other keys are swallowed (the overlay stays put).
func TestHelp_ToggleOverlay(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.relayout()

	// '?' opens the overlay and the frame shows the keybindings panel.
	opened, _ := m.Update(key('?'))
	om := opened.(Model)
	if !om.showHelp {
		t.Fatal("'?' should open the help overlay")
	}
	if !strings.Contains(plain(om.View().Content), "Help — keybindings") {
		t.Errorf("open overlay should render the help panel, got:\n%s", plain(om.View().Content))
	}

	// A non-close key is swallowed (overlay stays open, view unchanged).
	still, _ := om.Update(key('m'))
	sm := still.(Model)
	if !sm.showHelp {
		t.Error("keys other than esc/? must not close the overlay")
	}
	if sm.view != viewDashboard {
		t.Error("keys must be swallowed while the overlay is open (view changed)")
	}

	// esc closes it.
	closed, _ := sm.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
	if closed.(Model).showHelp {
		t.Error("esc should close the help overlay")
	}
}

// VAL-HELP-001: the overlay lists the current view's bindings — menu keys differ
// from dashboard keys — plus the always-available global keys.
func TestHelp_PerViewBindings(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40

	m.view = viewMenu
	m.showHelp = true
	menu := plain(m.View().Content)
	if !strings.Contains(menu, "select to add") {
		t.Errorf("menu help should mention selection, got:\n%s", menu)
	}
	for _, g := range []string{"cycle banner font", "toggle watch", "quit"} {
		if !strings.Contains(menu, g) {
			t.Errorf("help overlay missing global binding %q", g)
		}
	}

	m.view = viewCompare
	comp := plain(m.View().Content)
	if !strings.Contains(comp, "focus column") {
		t.Errorf("compare help should mention column focus, got:\n%s", comp)
	}
}

// VAL-HELP-001 (vim motions): j/k scroll the dashboard viewport just like the
// arrow keys, and g/G jump to top/bottom — consistent motions across views.
func TestVimMotions_DashboardScroll(t *testing.T) {
	m := NewModel(fixtureSnapshot(), false)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 8})
	mm := sized.(Model)

	for i := 0; i < 6; i++ {
		next, _ := mm.Update(key('j'))
		mm = next.(Model)
	}
	if mm.vp.YOffset() <= 0 {
		t.Fatalf("'j' should scroll the dashboard down, YOffset=%d", mm.vp.YOffset())
	}
	down := mm.vp.YOffset()

	upModel := mustModel(mm.Update(key('k')))
	if upModel.vp.YOffset() >= down {
		t.Errorf("'k' should scroll up: before=%d after=%d", down, upModel.vp.YOffset())
	}

	topModel := mustModel(mm.Update(key('g')))
	if topModel.vp.YOffset() != 0 {
		t.Errorf("'g' should jump to top, YOffset=%d", topModel.vp.YOffset())
	}
}

// mustModel unwraps the (tea.Model, tea.Cmd) pair from Update into an addressable
// Model value so pointer-receiver methods (e.g. viewport.YOffset) can be called.
func mustModel(tm tea.Model, _ tea.Cmd) Model { return tm.(Model) }

// runCmd executes a command and, if it yields a tea.BatchMsg (e.g. persist + a
// one-shot ClearScreen), runs each batched sub-command too — so tests can drive a
// batched command as the runtime would.
func runCmd(cmd tea.Cmd) {
	if cmd == nil {
		return
	}
	if batch, ok := cmd().(tea.BatchMsg); ok {
		for _, c := range batch {
			runCmd(c)
		}
	}
}

// VAL-HELP-001 (vim motions): j/k move the menu selection.
func TestVimMotions_MenuSelection(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.view = viewMenu

	down, _ := m.Update(key('j'))
	if down.(Model).menuIdx != 1 {
		t.Errorf("'j' should move menu down, menuIdx=%d", down.(Model).menuIdx)
	}
	up, _ := down.(Model).Update(key('k'))
	if up.(Model).menuIdx != 0 {
		t.Errorf("'k' should move menu up, menuIdx=%d", up.(Model).menuIdx)
	}
}
