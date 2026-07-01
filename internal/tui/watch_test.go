package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/snapshot"
)

// VAL-WATCH-001: 'w' toggles watch mode on and off; turning it on returns a tick
// command (starting the heartbeat) and the footer shows the "watch ●" indicator.
func TestWatch_Toggle(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 120, 40
	m.watchInterval = 10 * time.Millisecond

	on, cmd := m.Update(key('w'))
	om := on.(Model)
	if !om.watch {
		t.Fatal("'w' should turn watch on")
	}
	if cmd == nil {
		t.Error("turning watch on should start the heartbeat (return a tick cmd)")
	}
	if !strings.Contains(plain(om.footerView()), "watch ●") {
		t.Errorf("footer should show the watch indicator, got:\n%s", plain(om.footerView()))
	}

	off, _ := om.Update(key('w'))
	if off.(Model).watch {
		t.Error("'w' again should turn watch off")
	}
	if strings.Contains(plain(off.(Model).footerView()), "watch ●") {
		t.Error("footer should drop the watch indicator when off")
	}
}

// VAL-WATCH-001: a tick with watch on and a reloader attached kicks off exactly
// one async reload (guarded so overlapping ticks don't stack), and reschedules the
// next tick.
func TestWatch_TickKicksReloadOnce(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.watch = true
	m.watchInterval = 10 * time.Millisecond
	m.reload = func() (snapshot.Snapshot, error) { return fixtureSnapshot(), nil }

	first, cmd := m.onTick()
	if !first.reloading {
		t.Fatal("first tick should mark a reload in flight")
	}
	if cmd == nil {
		t.Fatal("tick should return commands (reschedule + reload)")
	}

	// A second tick while a reload is still in flight must NOT start another.
	second, _ := first.onTick()
	if !second.reloading {
		t.Error("reloading flag should stay set while a reload is in flight")
	}

	// When watch is off, the loop stops (no command).
	first.watch = false
	if _, cmd := first.onTick(); cmd != nil {
		t.Error("a tick with watch off should stop the loop (nil cmd)")
	}
}

// VAL-WATCH-001 (flicker-free): applying a refreshed snapshot preserves the scroll
// offset and the selection/focus indices — nothing jumps.
func TestWatch_SnapshotPreservesScrollAndSelection(t *testing.T) {
	m := NewModel(fixtureSnapshot(), false)
	sized, _ := m.Update(tea.WindowSizeMsg{Width: 100, Height: 8})
	mm := sized.(Model)

	// Scroll down and move the (menu) selection so there is state to preserve.
	for i := 0; i < 5; i++ {
		next, _ := mm.Update(key('j'))
		mm = next.(Model)
	}
	scroll := mm.vp.YOffset()
	if scroll == 0 {
		t.Fatal("precondition: expected the dashboard to have scrolled")
	}
	mm.menuIdx = 1

	// A refreshed snapshot arrives with slightly different numbers.
	fresh := fixtureSnapshot()
	fresh.Rating.TokenomicsMultiplier = 9.99
	after := mm.onSnapshot(snapshotMsg{snap: fresh})

	if after.vp.YOffset() != scroll {
		t.Errorf("scroll offset drifted across refresh: before=%d after=%d", scroll, after.vp.YOffset())
	}
	if after.menuIdx != 1 {
		t.Errorf("selection drifted across refresh: menuIdx=%d, want 1", after.menuIdx)
	}
	if after.snap.Rating.TokenomicsMultiplier != 9.99 {
		t.Error("refreshed snapshot data should be applied")
	}
	if after.reloading {
		t.Error("reloading flag should clear once the snapshot lands")
	}
}

// VAL-WATCH-001: a failed reload is ignored — the previous snapshot stays on
// screen (no crash, no blank).
func TestWatch_FailedReloadKeepsSnapshot(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.reloading = true
	got := m.onSnapshot(snapshotMsg{err: errFake})
	if got.reloading {
		t.Error("reloading should clear even on error")
	}
	if got.snap.Rating.Grade != fixtureSnapshot().Rating.Grade {
		t.Error("a failed reload must keep the previous snapshot")
	}
}

// errFake is a sentinel reload error for the failure-path test.
var errFake = fakeErr("boom")

type fakeErr string

func (e fakeErr) Error() string { return string(e) }
