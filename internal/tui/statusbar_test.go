package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	teatest "github.com/charmbracelet/x/exp/teatest/v2"
)

// BOTTOM-STACK-001: the full-width NOTES region describes the FOCUSED
// recommendation — effective ×, confidence, and its saved rationale (word-wrapped,
// no truncation) — and updates as the menu selection moves. (The rationale used to
// live in the single-line status bar; it now lives here.)
func TestNotes_FollowsMenuFocus(t *testing.T) {
	m := sizeModel(NewModel(menuFixtureSnapshot(), true), 220, 50)
	m = menuAt(m, "plan-arbitrage") // dashboard → menu, focus plan-arbitrage (order-robust)

	notes := plain(m.notesView())
	for _, want := range []string{"Plan arbitrage", "×40.0", "conf high",
		"Heavy non-sensitive work on a heavily-subsidized Max plan"} {
		mustContain(t, notes, want, "notes for focused plan-arbitrage")
	}

	// Move to codex-utilization (row 1) — the notes switch to ITS economics/why.
	m = press(m, "down")
	notes = plain(m.notesView())
	for _, want := range []string{"Codex utilization", "×3.36", "conf medium",
		"Deferring suitable work to Codex"} {
		mustContain(t, notes, want, "notes for focused codex-utilization")
	}
	if strings.Contains(notes, "Heavy non-sensitive work") {
		t.Error("notes did not update off the previous (plan-arbitrage) rationale")
	}

	// Move to auto-compaction (row 2).
	m = press(m, "down")
	notes = plain(m.notesView())
	for _, want := range []string{"Auto-compaction", "×3.67",
		"context re-processing cost accumulates"} {
		mustContain(t, notes, want, "notes for focused auto-compaction")
	}
}

// BOTTOM-STACK-001: in the compare view the notes track the selected recommendation
// row; on the dashboard (no per-item focus) there are no notes, and the status bar
// still renders its 3-mode line (mode-1's next-best-action by default).
func TestNotes_CompareAndDashboard(t *testing.T) {
	// Compare view: focus plan-arbitrage → its notes (order-robust: a pinned
	// rank-0 entry may lead the catalog).
	m := sizeModel(NewModel(menuFixtureSnapshot(), true), 220, 50)
	m = press(m, "c")
	m = press(m, "down") // skip the pinned rank-0 entry → plan-arbitrage
	notes := plain(m.notesView())
	mustContain(t, notes, "Plan arbitrage", "compare notes track selected row")
	mustContain(t, notes, "×40.0", "compare notes show effective multiplier")

	// Dashboard: no focused rec → notes absent, status bar still renders (mode-1).
	d := sizeModel(NewModel(menuFixtureSnapshot(), true), 220, 50)
	if got := d.notesView(); got != "" {
		t.Errorf("dashboard should have no notes, got %q", plain(got))
	}
	if !strings.Contains(plain(d.statusBarView()), "·") {
		t.Error("dashboard status bar should still render its 3-mode line")
	}
}

// BOTTOM-STACK-001: the notes WORD-WRAP (multi-line, full width) rather than
// truncating, and the status bar itself stays a single full-width row.
func TestNotes_WrapAndStatusBarSingleLine(t *testing.T) {
	m := sizeModel(NewModel(menuFixtureSnapshot(), true), 40, 20)
	m = menuAt(m, "plan-arbitrage") // focus the rec whose rationale is "Heavy non-sensitive work…"

	notes := plain(m.notesView())
	if !strings.Contains(notes, "\n") {
		t.Error("notes should word-wrap across multiple lines at a narrow width")
	}
	if !strings.Contains(notes, "Heavy non-sensitive work") {
		t.Errorf("notes must not truncate the rationale, got:\n%s", notes)
	}

	bar := plain(m.statusBarView())
	if strings.Contains(bar, "\n") {
		t.Errorf("status bar must be a single line, got:\n%q", bar)
	}
	if w := len([]rune(bar)); w > 40 {
		t.Errorf("status bar width = %d runes, want ≤ 40 (terminal width)", w)
	}
}

// FEATURE C (teatest): drive the real bubbletea loop — open the menu, see the
// focused item's rationale in the DETAILS SECTION, arrow down, and see the section
// retitle + re-describe for the next recommendation (R2/R3). A WIDE terminal (170
// cols) auto-shows the details section as the right side-split, the surface this test
// tracks across focus changes (the menu no longer has a bottom-notes fallback).
func TestStatusBar_Teatest_UpdatesOnFocusChange(t *testing.T) {
	tm := teatest.NewTestModel(t, NewModel(menuFixtureSnapshot(), true), teatest.WithInitialTermSize(170, 50))
	tm.Type("m")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown}) // skip the pinned rank-0 entry → focus plan-arbitrage
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(ansi.Strip(string(b)), "Heavy non-sensitive work")
	}, teatest.WithDuration(10*time.Second))

	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown}) // focus codex-utilization
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(ansi.Strip(string(b)), "Deferring suitable work to Codex")
	}, teatest.WithDuration(10*time.Second))

	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}
