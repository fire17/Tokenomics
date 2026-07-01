package tui

import (
	"strings"
	"testing"

	"tokenomics"
)

// #48: the help overlay groups the keybindings by purpose and, after them, shows the
// FULL release notes (EVERY version) drawn from the embedded RELEASE_NOTES.md.
func TestHelp_GroupedBindingsAndAllReleaseNotes(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 60)
	m.showHelp = true

	// The full content (pre-scroll) carries the groups + every release entry.
	full := plain(strings.Join(m.helpLines(), "\n"))

	for _, group := range []string{"this view", "banner", "session & data", "help & quit"} {
		mustContain(t, full, group, "grouped help section: "+group)
	}
	for _, kb := range []string{"cycle banner font", "toggle watch", "quit"} {
		mustContain(t, full, kb, "keybinding: "+kb)
	}
	mustContain(t, full, "Release notes", "release-notes section header")

	// EVERY version entry present — newest AND oldest (content-agnostic).
	titles := tokenomics.VersionTitles()
	if len(titles) < 2 {
		t.Fatalf("expected multiple release entries, got %d", len(titles))
	}
	mustContain(t, full, titles[0], "newest release entry")
	mustContain(t, full, titles[len(titles)-1], "oldest release entry (ALL entries shown)")
}

// #48: the help overlay is scrollable — j advances the scroll and changes the
// rendered window; g/G jump to top/bottom.
func TestHelp_Scrollable(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 100, 24) // short → content overflows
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

	// G jumps to the bottom (clamped to max); g back to the top.
	end := press(scrolled, "G")
	if end.helpScroll != end.helpMaxScroll() {
		t.Errorf("'G' should jump to the bottom: helpScroll=%d want %d", end.helpScroll, end.helpMaxScroll())
	}
	if home := press(end, "g"); home.helpScroll != 0 {
		t.Errorf("'g' should jump to the top, got %d", home.helpScroll)
	}
}
