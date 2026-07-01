package tui

import (
	"regexp"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// VAL-STATUSLINE-001: the '.' key cycles the bottom status line through its three
// modes and wraps; each cycle persists the choice via the injected saver.
func TestStatusModes_CycleAndPersist(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 40
	var saved []int
	m.saveStatusMode = func(mode int) error { saved = append(saved, mode); return nil }

	if m.statusMode != statusNextAction {
		t.Fatalf("default status mode = %d, want %d (next-action)", m.statusMode, statusNextAction)
	}
	seq := []statusMode{statusLiveValue, statusContext, statusNextAction}
	cur := m
	for i, want := range seq {
		next, _ := cur.Update(key('.'))
		cur = next.(Model)
		if cur.statusMode != want {
			t.Errorf("after %d× '.', mode = %d, want %d", i+1, cur.statusMode, want)
		}
		// Run just the persist command (the cycle also batches a clock tick, which
		// would block for the tick interval — not what we're verifying here).
		runCmd(cur.persistStatusModeCmd())
	}
	// Persisted the three transitions in order (1, 2, 0).
	want := []int{int(statusLiveValue), int(statusContext), int(statusNextAction)}
	if len(saved) != len(want) {
		t.Fatalf("persisted %d modes, want %d: %v", len(saved), len(want), saved)
	}
	for i := range want {
		if saved[i] != want[i] {
			t.Errorf("persisted modes = %v, want %v", saved, want)
			break
		}
	}
}

// VAL-STATUSLINE-001: each mode renders its intended content.
func TestStatusModes_Render(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 160, 40

	m.statusMode = statusNextAction
	action := plain(m.statusBarView())
	for _, want := range []string{"Biggest win", "ponytail", "press m to explore"} {
		if !strings.Contains(action, want) {
			t.Errorf("mode action missing %q in: %q", want, action)
		}
	}

	m.statusMode = statusLiveValue
	value := plain(m.statusBarView())
	for _, want := range []string{"tokenomics ×1.3", "wasted"} {
		if !strings.Contains(value, want) {
			t.Errorf("mode value missing %q in: %q", want, value)
		}
	}

	m.statusMode = statusContext
	ctx := plain(m.statusBarView())
	for _, want := range []string{"Claude Code", "2.1.197", "Max 20x", "watch", "dev"} {
		if !strings.Contains(ctx, want) {
			t.Errorf("mode context missing %q in: %q", want, ctx)
		}
	}
	if !regexp.MustCompile(`\d\d:\d\d`).MatchString(ctx) {
		t.Errorf("mode context should show a HH:MM clock, got: %q", ctx)
	}
}

// VAL-STATUSLINE-001: the status band is always a single full-width row regardless
// of mode (never wraps, never overflows).
func TestStatusModes_SingleFullWidthRow(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 60, 40
	for _, mode := range []statusMode{statusNextAction, statusLiveValue, statusContext} {
		m.statusMode = mode
		bar := plain(m.statusBarView())
		if strings.Contains(bar, "\n") {
			t.Errorf("mode %s status bar must be a single line", statusModeName(mode))
		}
		// Cell width (not rune count) — the mode-1 nudge starts with a wide emoji.
		if w := ansi.StringWidth(bar); w != 60 {
			t.Errorf("mode %s status bar cell width = %d, want 60 (full width)", statusModeName(mode), w)
		}
	}
}

// VAL-STATUSLINE-001: the clock tick only re-schedules while the context mode is
// active — so it costs nothing (and adds no flicker) in the other modes.
func TestStatusModes_ClockTickGated(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)

	m.statusMode = statusContext
	if _, cmd := m.Update(clockTickMsg{}); cmd == nil {
		t.Error("clock tick should reschedule while the context mode is active")
	}
	m.statusMode = statusLiveValue
	if _, cmd := m.Update(clockTickMsg{}); cmd != nil {
		t.Error("clock tick should stop when not in the context mode")
	}

	// Cycling INTO the context mode starts the clock (a non-nil command).
	m.statusMode = statusLiveValue
	if _, cmd := m.cycleStatusMode(); cmd == nil {
		t.Error("cycling into the context mode should start the clock tick")
	}
}
