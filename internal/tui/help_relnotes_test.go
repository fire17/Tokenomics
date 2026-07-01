package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"tokenomics"
)

// #12: the '?' help overlay is KEYBINDINGS ONLY — the full release-notes block is
// GONE from it (moved to Settings), and it now carries an always-visible NAVIGATION
// group so c/r/m are discoverable from any view.
func TestHelp_KeybindingsOnly_NoReleaseNotes(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 60)
	m.showHelp = true

	full := plain(strings.Join(m.helpLines(), "\n"))

	// The grouped keybindings are still present (this-view + globals).
	for _, group := range []string{"this view", "banner", "session & data", "help & quit", "navigation"} {
		mustContain(t, full, group, "grouped help section: "+group)
	}
	for _, kb := range []string{"cycle banner font", "toggle watch", "quit"} {
		mustContain(t, full, kb, "keybinding: "+kb)
	}

	// The NAVIGATION group documents the primary dashboard entry-actions (fixes the
	// user never seeing 'c' compare), each marked "(from dashboard)".
	for _, want := range []string{"compare", "rating", "recommendations", "(from dashboard)"} {
		mustContain(t, full, want, "navigation group entry: "+want)
	}
	// The nav keys themselves are listed.
	for _, k := range []string{"c ", "r ", "m / enter"} {
		if !strings.Contains(full, k) {
			t.Errorf("navigation group missing key %q\n%s", k, full)
		}
	}

	// The release-notes block is NO LONGER in the help overlay.
	if strings.Contains(full, "Release notes") {
		t.Errorf("'?' overlay must NOT contain the release-notes section anymore:\n%s", full)
	}
	titles := tokenomics.VersionTitles()
	if len(titles) < 2 {
		t.Fatalf("expected multiple release entries, got %d", len(titles))
	}
	for _, title := range []string{titles[0], titles[len(titles)-1]} {
		if strings.Contains(full, title) {
			t.Errorf("'?' overlay must NOT list release-notes version %q anymore", title)
		}
	}
}

// #12: every view's help overlay lists that view's own keys plus the global groups —
// content cross-checked against the real key handlers (compare shows 'a'/'A'/'d'/'x',
// menu shows the details toggle, etc.).
func TestHelp_EveryViewListsItsKeys(t *testing.T) {
	cases := []struct {
		view viewState
		want []string
	}{
		{viewDashboard, []string{"compare", "rating", "open recommendations", "spotlight", "yank", "insights"}},
		{viewMenu, []string{"select to add", "author", "toggle details", "submit"}},
		{viewDetail, []string{"move action", "run action"}},
		{viewCompare, []string{"focus column", "add mock column", "all-on", "remove mock column"}},
		{viewRating, []string{"back to dashboard"}},
		{viewSettings, []string{"move between settings", "adjust the focused setting", "Release notes", "reset all"}},
		{viewAuthoring, []string{"move between fields", "save the recommendation"}},
	}
	for _, tc := range cases {
		m := NewModel(fixtureSnapshot(), true)
		m.view = tc.view
		var b strings.Builder
		for _, kb := range m.viewBindings() {
			b.WriteString(kb.keys + " " + kb.desc + "\n")
		}
		got := b.String()
		for _, w := range tc.want {
			if !strings.Contains(got, w) {
				t.Errorf("view %v help missing %q\n%s", tc.view, w, got)
			}
		}
	}
}

// #12: the help overlay stays scrollable when it overflows a short terminal — j
// advances the scroll and changes the rendered window; g/G jump to top/bottom.
func TestHelp_Scrollable(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 100, 18) // short → content overflows
	m.showHelp = true
	if m.helpMaxScroll() <= 0 {
		t.Fatal("expected the help content to overflow a short terminal (scrollable)")
	}

	top := plain(m.helpView())
	scrolled := m
	for i := 0; i < 4; i++ {
		scrolled = press(scrolled, "j")
	}
	if scrolled.helpScroll == 0 {
		t.Error("'j' should scroll the help overlay down")
	}
	if plain(scrolled.helpView()) == top {
		t.Error("a scrolled help overlay should render a different window")
	}

	end := press(scrolled, "G")
	if end.helpScroll != end.helpMaxScroll() {
		t.Errorf("'G' should jump to the bottom: helpScroll=%d want %d", end.helpScroll, end.helpMaxScroll())
	}
	if home := press(end, "g"); home.helpScroll != 0 {
		t.Errorf("'g' should jump to the top, got %d", home.helpScroll)
	}
}

// #12: the Settings screen has a scrollable RELEASE-NOTES section reachable from the
// "Release notes" row — it renders EVERY version and scrolls with j/k, the wheel, and
// esc returns to the settings list.
func TestSettings_ReleaseNotesSection(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 100, 16) // short → notes overflow
	// Open Settings and focus the "Release notes" row.
	m = mustModel(m.toggleSettings())
	rows := settingsRows()
	relIdx := -1
	for i, r := range rows {
		if r.kind == setRelnotes {
			relIdx = i
		}
	}
	if relIdx < 0 {
		t.Fatal("settings should have a Release notes row")
	}
	m.settingsIdx = relIdx

	// Enter drills into the scrollable release-notes pane.
	m = press(m, "enter")
	if !m.settingsRelnotes {
		t.Fatal("enter on the Release notes row should open the release-notes pane")
	}

	// EVERY version renders in the pane content (newest AND oldest).
	full := plain(strings.Join(m.relnotesLines(), "\n"))
	mustContain(t, full, "Release notes", "release-notes pane header")
	titles := tokenomics.VersionTitles()
	if len(titles) < 2 {
		t.Fatalf("expected multiple release entries, got %d", len(titles))
	}
	mustContain(t, full, titles[0], "newest release entry")
	mustContain(t, full, titles[len(titles)-1], "oldest release entry (ALL versions shown)")

	// It is scrollable: content overflows, j scrolls, and the rendered window changes.
	if m.relnotesMaxScroll() <= 0 {
		t.Fatal("expected the release notes to overflow a short terminal (scrollable)")
	}
	top := plain(m.relnotesView())
	scrolled := m
	for i := 0; i < 3; i++ {
		scrolled = press(scrolled, "j")
	}
	if scrolled.relnotesScroll == 0 {
		t.Error("'j' should scroll the release-notes pane down")
	}
	if plain(scrolled.relnotesView()) == top {
		t.Error("a scrolled release-notes pane should render a different window")
	}

	// The mouse wheel scrolls it too.
	wheeled := mustModel(m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelDown}))
	if wheeled.relnotesScroll == 0 {
		t.Error("wheel-down should scroll the release-notes pane")
	}

	// esc returns to the settings list (not out of settings).
	back := press(scrolled, "esc")
	if back.settingsRelnotes {
		t.Error("esc should close the release-notes pane")
	}
	if back.view != viewSettings {
		t.Error("esc from the release-notes pane should return to the settings list, not exit settings")
	}
}
