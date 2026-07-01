package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// ctrlR is the ctrl+r keypress (its String() is "ctrl+r").
func ctrlR() tea.KeyPressMsg { return tea.KeyPressMsg{Code: 'r', Mod: tea.ModCtrl} }

// VAL-DEV-RELOAD-001: ctrl+r toggles dev-mode; while on the footer shows "dev ●".
// A second press turns it off. It is distinct from watch (both can be on).
func TestDev_ToggleKey(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.relayout()

	if strings.Contains(plain(m.footerView()), "dev ●") {
		t.Fatal("dev indicator should be off by default")
	}
	on, cmd := m.Update(ctrlR())
	om := on.(Model)
	if !om.dev {
		t.Fatal("ctrl+r should turn dev-mode on")
	}
	if cmd == nil {
		t.Error("enabling dev-mode should start the poll loop (non-nil cmd)")
	}
	if !strings.Contains(plain(om.footerView()), "dev ●") {
		t.Errorf("footer should show the dev indicator, got:\n%s", plain(om.footerView()))
	}
	// Toggling watch too — both coexist (distinct features).
	om.watch = true
	if f := plain(om.footerView()); !strings.Contains(f, "dev ●") || !strings.Contains(f, "watch ●") {
		t.Errorf("dev and watch indicators should coexist, got:\n%s", f)
	}

	off := mustModel(om.Update(ctrlR()))
	if off.dev {
		t.Error("ctrl+r again should turn dev-mode off")
	}
}

// VAL-DEV-RELOAD-001: a devReloadMsg (binary rebuilt) flags a re-exec request and
// flashes "↻ reloading…", then a devQuitMsg quits so bubbletea restores the
// terminal (cmd/main.go performs the actual syscall.Exec).
func TestDev_ReloadRequestAndQuit(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.dev = true
	m.relayout()

	reloaded, cmd := m.Update(devReloadMsg{})
	rm := reloaded.(Model)
	if !rm.reloadReq {
		t.Fatal("devReloadMsg should set reloadReq")
	}
	if cmd == nil {
		t.Error("devReloadMsg should return a command (the quit-after-flash tick)")
	}
	if !strings.Contains(plain(rm.footerView()), "reloading") {
		t.Errorf("footer should flash the reloading indicator, got:\n%s", plain(rm.footerView()))
	}

	quit, qcmd := rm.Update(devQuitMsg{})
	if !quit.(Model).quitting {
		t.Error("devQuitMsg should set quitting")
	}
	if qcmd == nil {
		t.Error("devQuitMsg should return tea.Quit")
	}
}

// VAL-DEV-RELOAD-001: Init starts the dev poll loop when dev-mode is on at startup.
func TestDev_InitStartsPoll(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	if m.Init() != nil {
		t.Fatal("Init should be nil with no watch/dev")
	}
	m.dev = true
	m.devStamp = "x"
	if m.Init() == nil {
		t.Error("Init should start the dev poll loop when dev-mode is on")
	}
}

// VAL-DEV-RELOAD-001: the view key round-trips so a reloaded process reopens the
// same screen; an unknown key degrades to the dashboard.
func TestViewKey_RoundTrip(t *testing.T) {
	for _, v := range []viewState{viewDashboard, viewMenu, viewDetail, viewAction, viewCompare, viewRating} {
		if got := viewFromKey(viewKey(v)); got != v {
			t.Errorf("view %d round-tripped to %d (key %q)", v, got, viewKey(v))
		}
	}
	if viewFromKey("bogus") != viewDashboard {
		t.Error("unknown resume-view key should fall back to the dashboard")
	}
}
