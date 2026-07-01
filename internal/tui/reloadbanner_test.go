package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"tokenomics"
	"tokenomics/internal/version"
)

// reloadedModel returns a sized dashboard model with the reload banner raised, as
// after a dev-mode re-exec launched with --reloaded.
func reloadedModel() Model {
	m := sizeModel(NewModel(menuFixtureSnapshot(), true), 120, 40)
	m.showReloadBanner = true
	return m
}

// VAL-DEV-RELOAD-001: with --reloaded, the banner shows line 1 (reloaded + version
// + build id) and the latest release-notes entry (title + concise what-changed),
// and it does NOT disturb the pinned bottom cluster (footer + status bar remain).
func TestReloadBanner_RendersVersionBuildAndChanges(t *testing.T) {
	m := reloadedModel()
	banner := plain(m.reloadBannerView())

	mustContain(t, banner, "Tokenomics reloaded", "banner line 1")
	mustContain(t, banner, "v"+version.Version, "banner shows the version")
	mustContain(t, banner, "build "+version.BuildID(), "banner shows the build id")
	mustContain(t, banner, "What changed", "banner shows the what-changed heading")
	// Surfaces the latest release-notes entry — asserted dynamically (the title's
	// first token, e.g. the version) so rolling a new entry never breaks this test.
	title, _ := tokenomics.LatestEntry()
	if fields := strings.Fields(title); len(fields) > 0 {
		mustContain(t, banner, fields[0], "banner surfaces the latest release-notes entry")
	}
	mustContain(t, banner, "•", "banner surfaces what-changed bullets")
	mustContain(t, banner, "dismiss", "banner shows the dismiss hint")

	// The full frame keeps the pinned bottom cluster (footer + status bar).
	frame := plain(m.composeScreen("BODY"))
	mustContain(t, frame, "Tokenomics reloaded", "frame includes the banner")
	mustContain(t, frame, "quit", "frame keeps the footer keybindings")
	if idx := strings.Index(frame, "reloaded"); idx < 0 || idx > strings.Index(frame, "quit") {
		t.Error("banner should render ABOVE the footer, not below it")
	}
}

// VAL-DEV-RELOAD-001: Init schedules the auto-dismiss tick only when the banner is up.
func TestReloadBanner_InitSchedulesAutoDismiss(t *testing.T) {
	off := NewModel(fixtureSnapshot(), true)
	if off.Init() != nil {
		t.Fatal("Init should be nil with no banner/watch/dev")
	}
	on := NewModel(fixtureSnapshot(), true)
	on.showReloadBanner = true
	if on.Init() == nil {
		t.Error("Init should schedule the auto-dismiss tick when the banner is up")
	}
}

// VAL-DEV-RELOAD-001: the auto-dismiss tick (reloadBannerDoneMsg) hides the banner
// after ~20s; a redundant tick after a manual dismiss is a harmless no-op.
func TestReloadBanner_AutoDismiss(t *testing.T) {
	m := reloadedModel()
	done, cmd := m.Update(reloadBannerDoneMsg{})
	dm := done.(Model)
	if dm.showReloadBanner {
		t.Error("reloadBannerDoneMsg should hide the banner")
	}
	if cmd == nil {
		t.Error("dismissing should clear the screen (geometry shrinks)")
	}
	// A second tick, already dismissed, is a no-op with no clear (no flicker).
	if _, cmd2 := dm.Update(reloadBannerDoneMsg{}); cmd2 != nil {
		t.Error("a redundant done-tick after dismissal should be a no-op")
	}
}

// VAL-DEV-RELOAD-001: ANY key dismisses the banner early and is swallowed (does not
// also navigate); quit keys still quit.
func TestReloadBanner_KeyDismissesEarly(t *testing.T) {
	// A navigation key ('m' would open the menu) only dismisses while the banner is up.
	m := reloadedModel()
	after := press(m, "m")
	if after.showReloadBanner {
		t.Error("a keypress should dismiss the banner")
	}
	if after.view != viewDashboard {
		t.Error("the dismissing key should be swallowed (must not navigate to the menu)")
	}

	// q still quits even with the banner up.
	q := reloadedModel()
	quit, qcmd := q.Update(tea.KeyPressMsg{Code: 'q', Text: "q"})
	if !quit.(Model).quitting || qcmd == nil {
		t.Error("q should still quit while the reload banner is up")
	}
}
