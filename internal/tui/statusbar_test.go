package tui

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	teatest "github.com/charmbracelet/x/exp/teatest/v2"
)

// FEATURE C: the bottom status bar describes the FOCUSED recommendation —
// effective ×, confidence, and its saved rationale — and updates as the menu
// selection moves. Proven deterministically at a wide width so the full rationale
// fits (the bar truncates gracefully at narrow widths, covered separately).
func TestStatusBar_FollowsMenuFocus(t *testing.T) {
	m := sizeModel(NewModel(menuFixtureSnapshot(), true), 220, 50)
	m = press(m, "m") // dashboard → menu, selection on plan-arbitrage (row 0)

	bar := plain(m.statusBarView())
	for _, want := range []string{"Plan arbitrage", "×40.0", "conf high",
		"Heavy non-sensitive work on a heavily-subsidized Max plan"} {
		mustContain(t, bar, want, "status bar for focused plan-arbitrage")
	}

	// Move to codex-utilization (row 1) — the bar switches to ITS economics/why.
	m = press(m, "down")
	bar = plain(m.statusBarView())
	for _, want := range []string{"Codex utilization", "×3.36", "conf medium",
		"Deferring suitable work to Codex"} {
		mustContain(t, bar, want, "status bar for focused codex-utilization")
	}
	if strings.Contains(bar, "Heavy non-sensitive work") {
		t.Error("status bar did not update off the previous (plan-arbitrage) rationale")
	}

	// Move to auto-compaction (row 2).
	m = press(m, "down")
	bar = plain(m.statusBarView())
	for _, want := range []string{"Auto-compaction", "×3.67",
		"context re-processing cost accumulates"} {
		mustContain(t, bar, want, "status bar for focused auto-compaction")
	}
}

// FEATURE C: in the side-by-side comparison view the status bar tracks the
// selected recommendation row, and on the dashboard (no per-item focus) it shows
// a summary line instead of a rationale.
func TestStatusBar_CompareAndDashboardSummary(t *testing.T) {
	// Compare view: selected row 0 → its rationale.
	m := sizeModel(NewModel(menuFixtureSnapshot(), true), 220, 50)
	m = press(m, "c")
	bar := plain(m.statusBarView())
	mustContain(t, bar, "Plan arbitrage", "compare status bar tracks selected row")
	mustContain(t, bar, "×40.0", "compare status bar shows effective multiplier")

	// Dashboard: no focused rec → a summary with the overall grade + rec count.
	d := sizeModel(NewModel(menuFixtureSnapshot(), true), 220, 50)
	sbar := plain(d.statusBarView())
	mustContain(t, sbar, "rating", "dashboard status summary shows rating")
	mustContain(t, sbar, "recommendations", "dashboard status summary shows rec count")
}

// FEATURE C: the status bar never overflows a narrow terminal — it stays a single
// line no more than the terminal width wide.
func TestStatusBar_TruncatesToWidth(t *testing.T) {
	m := sizeModel(NewModel(menuFixtureSnapshot(), true), 40, 20)
	m = press(m, "m")
	bar := plain(m.statusBarView())
	if strings.Contains(bar, "\n") {
		t.Errorf("status bar must be a single line, got:\n%q", bar)
	}
	if w := len([]rune(bar)); w > 40 {
		t.Errorf("status bar width = %d runes, want ≤ 40 (terminal width)", w)
	}
}

// FEATURE C (teatest): drive the real bubbletea loop — open the menu, see the
// focused item's rationale in the status bar, arrow down, and see the bar update
// to the next recommendation's rationale.
func TestStatusBar_Teatest_UpdatesOnFocusChange(t *testing.T) {
	tm := teatest.NewTestModel(t, NewModel(menuFixtureSnapshot(), true), teatest.WithInitialTermSize(220, 50))
	tm.Type("m")
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(ansi.Strip(string(b)), "Heavy non-sensitive work on a heavily-subsidized Max plan")
	}, teatest.WithDuration(10*time.Second))

	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown}) // focus codex-utilization
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(ansi.Strip(string(b)), "Deferring suitable work to Codex")
	}, teatest.WithDuration(10*time.Second))

	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}
