package tui

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

// rowIndexOf finds the settings row index for a given kind (test helper).
func rowIndexOf(kind settingKind) int {
	for i, r := range settingsRows() {
		if r.kind == kind {
			return i
		}
	}
	return -1
}

// #4: a left-click on a numeric setting's slider TRACK sets the value from the click's
// X column — far-left = the min rung, far-right = the max rung — and focuses the row.
func TestSettingsMouse_ClickSetsSliderValue(t *testing.T) {
	m := mustModel(sizeModel(NewModel(fixtureSnapshot(), true), 100, 40).toggleSettings())

	row := rowIndexOf(setAnimSpeed)
	if row < 0 {
		t.Fatal("no anim-speed row")
	}
	y := m.settingsRowY(row)

	// Click the RIGHT edge of the track → the max rung, and it focuses the row.
	xRight := settingsTrackX0() + settingsSliderCells - 1
	right := mustModel(m.Update(tea.MouseClickMsg{X: xRight, Y: y, Button: tea.MouseLeft}))
	if right.settingsIdx != row {
		t.Fatalf("click should focus row %d, got %d", row, right.settingsIdx)
	}
	if want := animSpeedSteps[len(animSpeedSteps)-1]; right.animSpeed != want {
		t.Errorf("click far-right should set anim speed to max %.2f, got %.2f", want, right.animSpeed)
	}

	// Click the LEFT edge → the min rung.
	left := mustModel(right.Update(tea.MouseClickMsg{X: settingsTrackX0(), Y: right.settingsRowY(row), Button: tea.MouseLeft}))
	if want := animSpeedSteps[0]; left.animSpeed != want {
		t.Errorf("click far-left should set anim speed to min %.2f, got %.2f", want, left.animSpeed)
	}
}

// #4: click-then-drag on a numeric row updates the value smoothly (Y is ignored so the
// grab locks to the row), and release ends the drag so later motion is inert.
func TestSettingsMouse_DragUpdatesSlider(t *testing.T) {
	m := mustModel(sizeModel(NewModel(fixtureSnapshot(), true), 100, 40).toggleSettings())

	row := rowIndexOf(setWatchInterval)
	y := m.settingsRowY(row)

	// Press at the far-left: starts a drag on this row and sets the min interval.
	down := mustModel(m.Update(tea.MouseClickMsg{X: settingsTrackX0(), Y: y, Button: tea.MouseLeft}))
	if down.settingsDragRow != row {
		t.Fatalf("clicking a numeric row should start a drag on it, dragRow=%d", down.settingsDragRow)
	}
	if want := watchSteps[0]; down.watchInterval != want {
		t.Errorf("press far-left should set watch interval to %s, got %s", want, down.watchInterval)
	}

	// Drag to the far-right with a wildly different Y — Y must be ignored, X wins.
	xRight := settingsTrackX0() + settingsSliderCells - 1
	dragged := mustModel(down.Update(tea.MouseMotionMsg{X: xRight, Y: y + 9, Button: tea.MouseLeft}))
	if want := watchSteps[len(watchSteps)-1]; dragged.watchInterval != want {
		t.Errorf("drag far-right should set watch interval to max %s, got %s", want, dragged.watchInterval)
	}

	// Release ends the drag.
	released := mustModel(dragged.Update(tea.MouseReleaseMsg{X: xRight, Y: y, Button: tea.MouseLeft}))
	if released.settingsDragRow != -1 {
		t.Errorf("release should end the drag, dragRow=%d", released.settingsDragRow)
	}

	// After release, motion no longer changes the value.
	noop := mustModel(released.Update(tea.MouseMotionMsg{X: settingsTrackX0(), Y: released.settingsRowY(row), Button: tea.MouseLeft}))
	if noop.watchInterval != watchSteps[len(watchSteps)-1] {
		t.Errorf("motion after release must not change the value, got %s", noop.watchInterval)
	}
}

// #4: clicking a BOOL/ENUM row (not a slider) toggles/cycles it, like enter would.
func TestSettingsMouse_ClickTogglesBoolRow(t *testing.T) {
	m := mustModel(sizeModel(NewModel(fixtureSnapshot(), true), 100, 40).toggleSettings())

	row := rowIndexOf(setTips)
	y := m.settingsRowY(row)
	before := m.tipsDisabled
	clicked := mustModel(m.Update(tea.MouseClickMsg{X: 4, Y: y, Button: tea.MouseLeft}))
	if clicked.tipsDisabled == before {
		t.Errorf("clicking the tips (bool) row should toggle it: %v → %v", before, clicked.tipsDisabled)
	}
	if clicked.settingsDragRow != -1 {
		t.Errorf("clicking a non-numeric row must NOT start a slider drag, dragRow=%d", clicked.settingsDragRow)
	}
}

// #4: mouse events in a non-settings view are ignored by the new Click/Motion/Release
// cases (wheel-only behavior elsewhere is unchanged).
func TestSettingsMouse_IgnoredOutsideSettings(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 100, 40) // dashboard
	before := m.animSpeed
	after := mustModel(m.Update(tea.MouseClickMsg{X: 20, Y: 5, Button: tea.MouseLeft}))
	if after.view != viewDashboard || after.animSpeed != before {
		t.Errorf("a click outside settings must be a no-op")
	}
}
