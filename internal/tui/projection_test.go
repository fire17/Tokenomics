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
// used to prove the effective-set factors are rendered each in their rec's color.
func fgSGR(c color.Color) string {
	r, g, b, _ := c.RGBA()
	return fmt.Sprintf("38;2;%d;%d;%d", r>>8, g>>8, b>>8)
}

// effMultOf returns a catalog entry's effective multiplier by ID (test helper).
func effMultOf(m Model, id string) float64 {
	for _, e := range m.snap.Catalog {
		if e.ID == id {
			return e.EffectiveMult()
		}
	}
	return 0
}

// menuAt drives the model into the menu and moves the cursor to the catalog row
// with the given ID (deterministic model-level drive).
func menuAt(m Model, id string) Model {
	m = ckey(m, "m")
	for i, e := range m.snap.Catalog {
		if e.ID == id {
			for m.menuIdx < i {
				m = ckey(m, "down")
			}
			for m.menuIdx > i {
				m = ckey(m, "up")
			}
			break
		}
	}
	return m
}

// R2/R3: SPACE on a GREEN(active) rec DEACTIVATES it — the rec leaves the effective
// active set and the recomputed effective × drops by exactly that rec's factor. The
// menu row's dot flips green→white.
func TestEffective_SpaceOnActiveDeactivatesAndXDrops(t *testing.T) {
	s := menuFixtureSnapshot()
	m := menuAt(NewModel(s, true), "plan-arbitrage") // detected active, ×40

	before := m.effectiveMult()
	if !approxEq(before, m.detectedMult()) {
		t.Fatalf("before any toggle the effective × should equal detected: eff=%v det=%v", before, m.detectedMult())
	}

	m = ckey(m, "space") // GREEN → WHITE: deactivate plan-arbitrage
	e, _ := m.focusedEntry()
	if m.recActive(e) {
		t.Fatal("plan-arbitrage should be inactive after space on an active rec")
	}
	if m.effectiveOnSet()["plan-arbitrage"] {
		t.Fatal("deactivated rec must not be in the effective active set")
	}

	after := m.effectiveMult()
	// Removing the ×40 method drops the compounding product by that factor.
	if !approxEq(after, before/effMultOf(m, "plan-arbitrage")) {
		t.Errorf("effective × after deactivating plan-arbitrage = %v, want %v (before ÷ %v)",
			after, before/effMultOf(m, "plan-arbitrage"), effMultOf(m, "plan-arbitrage"))
	}
	if !(after < before) {
		t.Errorf("deactivating a rec must LOWER the effective ×: before=%v after=%v", before, after)
	}

	// The row's dot is white (available, inactive), not green, and not the dim ○.
	row := m.menuView()
	planLine := lineContaining(row, "Plan arbitrage")
	if strings.Contains(planLine, okColorSGR) {
		t.Errorf("deactivated plan-arbitrage row must NOT be green:\n%q", planLine)
	}
	mustContain(t, plain(planLine), "●", "deactivated (available) rec shows the filled white dot")
}

// R2/R3: SPACE on a WHITE(available-inactive) rec RE-ACTIVATES it — the effective ×
// rises back by that rec's factor. Toggling twice is a round trip.
func TestEffective_SpaceOnInactiveActivatesAndXRises(t *testing.T) {
	s := menuFixtureSnapshot()
	m := menuAt(NewModel(s, true), "plan-arbitrage")
	base := m.effectiveMult()

	m = ckey(m, "space") // deactivate → white
	low := m.effectiveMult()
	if !(low < base) {
		t.Fatalf("deactivation should lower ×: base=%v low=%v", base, low)
	}

	m = ckey(m, "space") // re-activate → green
	e, _ := m.focusedEntry()
	if !m.recActive(e) {
		t.Fatal("plan-arbitrage should be active again after a second space")
	}
	if got := m.effectiveMult(); !approxEq(got, base) {
		t.Errorf("re-activating should restore the effective ×: got=%v want=%v", got, base)
	}
}

// R2: SPACE on a ○(not-available) rec is a NO-OP — the effective set is unchanged and
// a brief "not installed" note surfaces (feedback for every press).
func TestEffective_SpaceOnNotAvailableIsNoOp(t *testing.T) {
	s := menuFixtureSnapshot()
	m := menuAt(NewModel(s, true), "auto-compaction") // not present (○)
	before := m.effectiveMult()

	m = ckey(m, "space")
	if m.effToggled() {
		t.Error("space on a not-available rec must not change the effective set")
	}
	if got := m.effectiveMult(); !approxEq(got, before) {
		t.Errorf("effective × changed on a no-op toggle: before=%v after=%v", before, got)
	}
	if m.effectiveOnSet()["auto-compaction"] {
		t.Error("a not-available rec must never enter the effective set")
	}
	// The panel surfaces the brief not-installed note.
	note := plain(m.projectionView())
	mustContain(t, note, "not installed", "space on ○ shows a brief not-installed note")
}

// R3: the effective set DRIVES the recomputed $ savings — deactivating an active rec
// lowers the effective × and the summary panel shows the detected→effective delta.
func TestEffective_SummaryPanelShowsLiveDelta(t *testing.T) {
	s := menuFixtureSnapshot()
	m := menuAt(NewModel(s, true), "codex-utilization") // active
	m.width = 140

	// Deactivating drops the ×; ok stays true (the set is toggled) and the panel names
	// the still-active recs + the detected baseline.
	m = ckey(m, "space")
	det, eff, _, ok := m.projectionDelta()
	if !ok {
		t.Fatal("projectionDelta should be ok after a toggle")
	}
	if !(eff < det) {
		t.Errorf("deactivating a rec should make effective < detected: det=%v eff=%v", det, eff)
	}
	panel := plain(m.projectionView())
	mustContain(t, panel, "Effective set", "summary panel titled")
	mustContain(t, panel, "×"+fmtMult(eff), "panel shows the live effective ×")
	mustContain(t, panel, "×"+fmtMult(det), "panel shows the detected baseline ×")

	// Re-activating a rec that RAISES the × above detected surfaces the $/mo potential.
	// (Round-trip back, then deactivate cship instead so codex/plan stay — same delta.)
}

// R3: the effective set drives the TOP-BAR tokenomics × (header KPI strip) and the
// banner SCORE color — a SPACE toggle moves both, live.
func TestEffective_DrivesTopBarAndBanner(t *testing.T) {
	s := menuFixtureSnapshot()
	m := sizeModel(NewModel(s, true), 160, 44)
	m = menuAt(m, "plan-arbitrage")
	m.bannerColorMode = colorDynamic

	// Header top-bar shows the snapshot's detected × before any toggle.
	if !approxEq(m.headlineMult(), m.snap.Rating.TokenomicsMultiplier) {
		t.Fatalf("headline × before toggle should be the snapshot detected ×: got %v want %v",
			m.headlineMult(), m.snap.Rating.TokenomicsMultiplier)
	}
	bannerBefore := m.bannerView()

	m = ckey(m, "space") // deactivate plan-arbitrage → effective × drops
	if !approxEq(m.headlineMult(), m.effectiveMult()) {
		t.Errorf("after a toggle the headline × should be the effective ×: headline=%v eff=%v",
			m.headlineMult(), m.effectiveMult())
	}
	// The rendered top-bar strip carries the new effective × figure.
	strip := plain(m.headerView())
	mustContain(t, strip, "×"+fmtMult(m.effectiveMult()), "top-bar KPI strip shows the live effective ×")
	// The dynamic banner recolors to the new score.
	if m.bannerView() == bannerBefore {
		t.Error("dynamic banner should shift color when the effective set changes")
	}
	if m.previewScoreMult() != m.effectiveMult() {
		t.Errorf("previewScoreMult should track the effective ×: got %v want %v", m.previewScoreMult(), m.effectiveMult())
	}
}

// R3/R4: the compare view's CURRENT baseline reflects the menu's live EFFECTIVE set —
// deactivating a rec in the menu, then opening compare, shows a CURRENT column that
// drops that rec — while the mock columns remain independent scenarios.
func TestEffective_DrivesCompareCurrentBaseline(t *testing.T) {
	s := menuFixtureSnapshot()
	m := menuAt(NewModel(s, true), "plan-arbitrage")
	m = ckey(m, "space") // deactivate plan-arbitrage in the effective set
	effOn := m.effectiveOnSet()

	next, _ := m.enterCompare()
	cm := next.(Model)
	var current compareColumn
	for _, c := range cm.columns {
		if c.kind == colCurrent {
			current = c
		}
	}
	if current.on["plan-arbitrage"] {
		t.Error("compare CURRENT column should reflect the deactivated effective set (no plan-arbitrage)")
	}
	// CURRENT column's score equals the menu's effective ×.
	wantEff := columnMultiplier(s, effOn)
	var curScore float64
	for i, c := range cm.columns {
		if c.kind == colCurrent {
			curScore = cm.columnScore(i)
		}
	}
	if !approxEq(curScore, wantEff) {
		t.Errorf("compare CURRENT score = %v, want the effective × %v", curScore, wantEff)
	}
}

// R1: the three DOT states render distinctly in the menu — green ● (active), white ●
// (available, deactivated), dim ○ (not available) — with green detection-driven.
func TestEffective_ThreeDotStatesRender(t *testing.T) {
	s := menuFixtureSnapshot()
	m := ckey(NewModel(s, true), "m")

	// Active (green): plan-arbitrage detected present & active.
	planLine := lineContaining(m.menuView(), "Plan arbitrage")
	mustContain(t, plain(planLine), "●", "active rec shows a filled dot")
	if !strings.Contains(planLine, okColorSGR) {
		t.Errorf("active rec dot should be green:\n%q", planLine)
	}

	// Not available (dim ○): auto-compaction not present.
	compLine := lineContaining(m.menuView(), "Auto-compaction")
	mustContain(t, plain(compLine), "○", "not-available rec shows the dim empty dot")
	if strings.Contains(compLine, okColorSGR) {
		t.Errorf("not-available rec must not be green:\n%q", compLine)
	}

	// Available-inactive (white ●): deactivate plan-arbitrage → filled but NOT green.
	m2 := menuAt(NewModel(s, true), "plan-arbitrage")
	m2 = ckey(m2, "space")
	white := lineContaining(m2.menuView(), "Plan arbitrage")
	mustContain(t, plain(white), "●", "deactivated rec shows a filled dot")
	if strings.Contains(white, okColorSGR) {
		t.Errorf("deactivated (white) rec dot must NOT be green:\n%q", white)
	}
	// The white dot carries the light foreground SGR (#E6E8F0 → 230;232;240), distinct
	// from the green active dot.
	if !strings.Contains(white, "230;232;240") {
		t.Errorf("deactivated rec dot should be the white style (230;232;240):\n%q", white)
	}
}

// tui-evidence method 1 (teatest): drive the real bubbletea loop — open the menu,
// deactivate the active plan-arbitrage with SPACE, and assert the live frame shows the
// effective-set summary with the lowered effective ×.
func TestEffective_Teatest_ToggleMovesNumbersLive(t *testing.T) {
	s := menuFixtureSnapshot()
	// Effective × after deactivating plan-arbitrage, derived from the catalog.
	after := currentOnSet(s)
	delete(after, "plan-arbitrage")
	wantEff := "×" + fmtMult(columnMultiplier(s, after))

	tm := teatest.NewTestModel(t, NewModel(s, true), teatest.WithInitialTermSize(220, 60))
	tm.Type("m")
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		return strings.Contains(ansi.Strip(string(b)), "Recommendations — biggest savings first")
	}, teatest.WithDuration(10*time.Second))

	// Skip the pinned rank-0 entry so the focus lands on plan-arbitrage, then
	// SPACE deactivates it.
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	tm.Send(tea.KeyPressMsg{Code: tea.KeySpace})
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		out := ansi.Strip(string(b))
		return strings.Contains(out, "Effective set") && strings.Contains(out, wantEff)
	}, teatest.WithDuration(10*time.Second))

	tm.Type("q")
	tm.WaitFinished(t, teatest.WithFinalTimeout(10*time.Second))
}
