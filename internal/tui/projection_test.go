package tui

import (
	"fmt"
	"image/color"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	teatest "github.com/charmbracelet/x/exp/teatest/v2"
)

// fgSGR is the truecolor foreground escape body for c (e.g. "38;2;0;229;196"),
// used to prove the Projection factors are rendered each in their rec's color.
func fgSGR(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("38;2;%d;%d;%d", r>>8, g>>8, b>>8)
}

// TestMenu_SpaceSelectsShowsProjection: pressing space marks recs (a state
// separate from detection), and selecting two not-yet-active recs shows the
// color-distinct Projection panel with the correct compounded × and color-coded
// factors (VAL feel-test round B1 priority item).
func TestMenu_SpaceSelectsShowsProjection(t *testing.T) {
	s := menuFixtureSnapshot()
	m := ckey(NewModel(s, true), "m") // dashboard → menu
	if m.view != viewMenu {
		t.Fatalf("did not enter menu, got %v", m.view)
	}

	// No selection yet → no Projection.
	if got := m.projectionView(); got != "" {
		t.Fatalf("projection should be empty before any selection, got:\n%s", plain(got))
	}

	// Select auto-compaction (idx 2, ×3.67, NA/not-active) then model-auto-select
	// (idx 13, ×1.3 after the #19 recalibration, not-active) by moving the cursor and
	// pressing space. (Exact factors are derived from the catalog below, so the recal
	// can't stale the assertions — only this note.)
	m = ckey(m, "down")
	m = ckey(m, "down") // idx 2
	m = ckey(m, "space")
	for i := 0; i < 11; i++ {
		m = ckey(m, "down") // idx 13
	}
	m = ckey(m, "space")

	// The menu row shows the selection marker.
	if !strings.Contains(plain(m.menuView()), "[x]") {
		t.Errorf("selected rows must show the [x] marker:\n%s", plain(m.menuView()))
	}

	proj := m.projectionView()
	if proj == "" {
		t.Fatal("projection panel should be shown with 2 selected not-active recs")
	}
	flat := plain(proj)

	// (a) both to-be-added recs named.
	mustContain(t, flat, "Projection", "projection title")
	mustContain(t, flat, "Auto-compaction", "projection names auto-compaction")
	mustContain(t, flat, "Model auto-select", "projection names model-auto-select")

	// (b) compounding formula, factors in catalog order (auto-compaction before
	// model-auto-select) → compounded = columnMultiplier of the added set. DERIVED
	// from the catalog so recalibrating either multiplier can't stale this test.
	effMult := func(id string) float64 {
		for _, e := range s.Catalog {
			if e.ID == id {
				return e.EffectiveMult()
			}
		}
		return 0
	}
	addOn := map[string]bool{"auto-compaction": true, "model-auto-select": true}
	mustContain(t, flat, "×"+fmtMult(effMult("auto-compaction")), "formula factor auto-compaction")
	mustContain(t, flat, "×"+fmtMult(effMult("model-auto-select")), "formula factor model-auto-select")
	mustContain(t, flat, "= ×"+fmtMult(columnMultiplier(s, addOn)), "formula compounded result")

	// (c) projected tokenomics × over {active ∪ selected}, and the current × it
	// starts from. Current active = {plan-arbitrage×40, codex×3.36, cship×1.10} =
	// ×147.84; projected multiplies in the two selected.
	union := currentOnSet(s)
	union["auto-compaction"] = true
	union["model-auto-select"] = true
	wantCur := fmtMult(columnMultiplier(s, currentOnSet(s)))
	wantProj := fmtMult(columnMultiplier(s, union))
	if wantCur != "147.84" {
		t.Fatalf("fixture current multiplier drifted: got %s want 147.84", wantCur)
	}
	mustContain(t, flat, "×"+wantCur, "projection shows current ×")
	mustContain(t, flat, "×"+wantProj, "projection shows projected ×")

	// (c) projected $ savings vs current is present (fixture has monthly spend).
	mustContain(t, flat, "/mo", "projection shows $ potential per month")

	// (b) color-coded factors: each factor rendered in its rec's distinct color.
	if !strings.Contains(proj, fgSGR(projFactorColor(0))) {
		t.Errorf("first factor not colored with palette[0] (%s):\n%q", fgSGR(projFactorColor(0)), proj)
	}
	if !strings.Contains(proj, fgSGR(projFactorColor(1))) {
		t.Errorf("second factor not colored with palette[1] (%s):\n%q", fgSGR(projFactorColor(1)), proj)
	}

	// (d) hint text.
	mustContain(t, flat, "submit to apply", "projection submit hint")
}

// TestMenu_DeselectHidesProjection: toggling a selected rec off removes it from
// the projection; with nothing left to add the panel disappears entirely.
func TestMenu_DeselectHidesProjection(t *testing.T) {
	s := menuFixtureSnapshot()
	m := ckey(NewModel(s, true), "m")
	m = ckey(m, "down")
	m = ckey(m, "down") // idx 2 auto-compaction (not active)
	m = ckey(m, "space")
	if m.projectionView() == "" {
		t.Fatal("projection should appear after selecting a not-active rec")
	}
	m = ckey(m, "space") // deselect
	if got := m.projectionView(); got != "" {
		t.Errorf("projection should be hidden after deselecting, got:\n%s", plain(got))
	}
}

// TestMenu_ActiveRecsDontInflateProjection: selecting an already-active rec does
// NOT add it to the projection (it is already counted in the current multiplier),
// so a projection built only from active selections stays hidden, and a mixed
// selection projects only the not-yet-active rec.
func TestMenu_ActiveRecsDontInflateProjection(t *testing.T) {
	s := menuFixtureSnapshot()

	// Select ONLY plan-arbitrage (idx 0, already active) → nothing to ADD, but the
	// panel still appears with the "already active" note (feedback for every press),
	// and it must NOT project a compounding gain.
	m := ckey(NewModel(s, true), "m")
	m = ckey(m, "space") // idx 0 plan-arbitrage (present)
	note := plain(m.projectionView())
	mustContain(t, note, "already active", "selecting an active rec shows the already-active note")
	if strings.Contains(note, "→ ×") || strings.Contains(note, "potential vs current") {
		t.Errorf("active-only selection must not project a compounding gain, got:\n%s", note)
	}

	// Now also select model-auto-select (idx 13, not active). Only it is added.
	for i := 0; i < 13; i++ {
		m = ckey(m, "down")
	}
	m = ckey(m, "space")
	flat := plain(m.projectionView())
	mustContain(t, flat, "Model auto-select", "mixed selection projects the not-active rec")
	if strings.Contains(flat, "Plan arbitrage") {
		t.Errorf("active plan-arbitrage must not appear as a to-be-added factor:\n%s", flat)
	}
	// Added factor is only model-auto-select (plan-arbitrage's ×40 is not a NEW
	// factor). Derived from the catalog so a recalibration can't stale it.
	addOnly := map[string]bool{"model-auto-select": true}
	mustContain(t, flat, "= ×"+fmtMult(columnMultiplier(s, addOnly)), "added compounded result is only the not-active rec")
}

// TestMenu_ActiveSelectionShowsNote: space-selecting an already-active rec still
// shows the Projection panel — the full-width "already active" note explaining the
// rec is already in the current ×N baseline — so every space-press gives feedback.
func TestMenu_ActiveSelectionShowsNote(t *testing.T) {
	m := ckey(NewModel(menuFixtureSnapshot(), true), "m")
	m.width = 120
	m = ckey(m, "space") // idx 0 plan-arbitrage (already active)

	note := plain(m.projectionView())
	for _, want := range []string{"already active", "Plan arbitrage", "baseline"} {
		mustContain(t, note, want, "already-active projection note")
	}
	// It renders as a bordered panel (the shared projection box style).
	if !strings.ContainsAny(note, "╭╰─") {
		t.Errorf("active-active note should render as a bordered panel, got:\n%s", note)
	}
}

// TestMenu_SubmitIsMock: the submit keybind is a placeholder this phase — it shows
// mock text and performs no install/enable (AGENTS.md rule #3).
func TestMenu_SubmitIsMock(t *testing.T) {
	s := menuFixtureSnapshot()
	m := ckey(NewModel(s, true), "m")
	m = ckey(m, "down")
	m = ckey(m, "down") // idx 2 auto-compaction
	m = ckey(m, "space")
	m = ckey(m, "s") // submit (mock)
	flat := plain(m.projectionView())
	if !strings.Contains(strings.ToLower(flat), "mock") {
		t.Errorf("submit must show mock placeholder text, got:\n%s", flat)
	}
	if !strings.Contains(strings.ToLower(flat), "nothing was installed") {
		t.Errorf("submit must state nothing was installed:\n%s", flat)
	}
}

// tui-evidence method 1 (teatest): drive the real bubbletea loop — open the menu,
// select two not-active recs with space, and assert the live frame shows the
// Projection panel with the compounded ×, then submit (mock) and see the notice.
func TestMenu_Teatest_ProjectionAppears(t *testing.T) {
	tm := teatest.NewTestModel(t, NewModel(menuFixtureSnapshot(), true), teatest.WithInitialTermSize(220, 60))
	// Compounded result derived from the catalog (robust to multiplier recalibration).
	wantCompound := "= ×" + fmtMult(columnMultiplier(menuFixtureSnapshot(),
		map[string]bool{"auto-compaction": true, "model-auto-select": true}))
	tm.Type("m")
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(ansi.Strip(string(b)), "Recommendations — biggest savings first")
	}, teatest.WithDuration(10*time.Second))

	// Select auto-compaction (idx 2) and model-auto-select (idx 13).
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	tm.Send(tea.KeyPressMsg{Code: tea.KeySpace})
	for i := 0; i < 11; i++ {
		tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	}
	tm.Send(tea.KeyPressMsg{Code: tea.KeySpace})

	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		s := ansi.Strip(string(b))
		return strings.Contains(s, "Projection") &&
			strings.Contains(s, wantCompound)
	}, teatest.WithDuration(10*time.Second))

	// Submit is a mock.
	tm.Send(tea.KeyPressMsg{Code: 's', Text: "s"})
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(strings.ToLower(ansi.Strip(string(b))), "mock")
	}, teatest.WithDuration(10*time.Second))

	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}
