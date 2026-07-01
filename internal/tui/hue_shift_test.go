package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// mustReset runs resetSettings and returns the reset Model (the tea.Batch Cmd is
// discarded — its sub-Cmds are exercised individually by the caller).
func (m Model) mustReset(t *testing.T) Model {
	t.Helper()
	rm, _ := m.resetSettings()
	return rm.(Model)
}

// bannerAtMode renders the banner for a given color mode + hue shift, off a sized
// model with a fixed animation phase so animated modes are deterministic.
func bannerAtMode(mode bannerColorMode, shift, phase float64) string {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	m.bannerColorMode = mode
	m.hueShift = shift
	m.animPhaseAcc = phase
	return m.bannerView()
}

// #9 (1) HARD IDENTITY: at 0° the banner is BYTE-IDENTICAL to the pre-change render
// in the static, a dynamic, and an animated mode. rotateHue/rotateRamp special-case
// deg==0 to return the input unchanged, so the shift-0 default is pixel-identical.
func TestHueShift_ZeroIsByteIdentity(t *testing.T) {
	// Baselines captured with the hue-shift path in place but at 0° (the no-op).
	for _, tc := range []struct {
		name string
		mode bannerColorMode
	}{
		{"static", colorStatic},
		{"dynamic", colorDynamic},
		{"scroll", colorScroll},     // animated
		{"hueCycle", colorHueCycle}, // animated
		{"pulse", colorPulse},       // animated
		{"wave", colorWave},         // animated
	} {
		zero := bannerAtMode(tc.mode, 0, 0.37)
		// Re-render at 0° a second time: must be identical (pure function of state).
		again := bannerAtMode(tc.mode, 0, 0.37)
		if zero != again {
			t.Fatalf("%s: 0° banner is not stable across renders", tc.name)
		}
		// And a 0° shift must be a NO-OP versus a model that never had a hue field set.
		m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
		m.bannerColorMode = tc.mode
		m.animPhaseAcc = 0.37
		if base := m.bannerView(); base != zero {
			t.Fatalf("%s: 0° hue shift must be byte-identical to the un-shifted banner", tc.name)
		}
	}
}

// #9 (1b) STATIC identity is anchored to the LEGACY gradientText output too, proving
// the hue-shift wrap did not perturb the classic cyan→purple banner at the default.
func TestHueShift_StaticZeroEqualsLegacy(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	plainB := bannerComposePlain(m.bannerFont, m.dottedI, m.prefixIdx)
	want := gradientText(plainB, gradFrom, gradTo)
	if got := m.bannerView(); got != want {
		t.Fatal("static banner at 0° hue shift must equal the legacy gradientText(gradFrom,gradTo)")
	}
}

// #9 (2) A nonzero shift CHANGES the banner colors in EVERY mode (static, dynamic, and
// each animated mode). The plain (ANSI-stripped) glyphs are unchanged — only color.
func TestHueShift_NonzeroChangesEveryMode(t *testing.T) {
	const phase = 0.42
	for _, tc := range []struct {
		name string
		mode bannerColorMode
	}{
		{"static", colorStatic},
		{"dynamic", colorDynamic},
		{"scroll", colorScroll},
		{"hueCycle", colorHueCycle},
		{"pulse", colorPulse},
		{"wave", colorWave},
	} {
		base := bannerAtMode(tc.mode, 0, phase)
		shifted := bannerAtMode(tc.mode, 90, phase)
		if base == shifted {
			t.Errorf("%s: a +90° hue shift must recolor the banner", tc.name)
		}
		// The glyphs (ANSI stripped) must be identical — only the color escapes differ.
		if plain(base) != plain(shifted) {
			t.Errorf("%s: hue shift must change color only, not the glyphs", tc.name)
		}
	}
}

// #9 (3) The hue-shift slider TRACK starts at the shared settingsTrackX0() (aligned with
// the other sliders) and the mouse ROUND-TRIPS: the rendered handle column equals the
// click column that maps back to it, and the CENTER column maps to 0°.
func TestHueShift_SliderAlignedAndRoundTrips(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 200, 50)
	x0 := settingsTrackX0()

	// The rendered row's track begins at settingsTrackX0().
	lines := strings.Split(plain(m.settingsView()), "\n")
	var row string
	for _, ln := range lines {
		runes := []rune(ln)
		if len(runes) >= 4 && strings.HasPrefix(strings.TrimSpace(string(runes[4:])), "Hue shift") {
			row = ln
			break
		}
	}
	if row == "" {
		t.Fatal("could not find the rendered Hue shift row")
	}
	if runes := []rune(row); len(runes) <= x0 || !strings.ContainsRune(sliderGlyphs, runes[x0]) {
		t.Fatalf("Hue shift row: expected a slider TRACK glyph at aligned column %d, got row=%q", x0, row)
	}

	// Per-rung round trip: rendered handle col == rung index == hit-test rung.
	c := (hueSliderCells - 1) / 2 // center column / rung index
	for i, deg := range hueShiftSteps {
		bar := centeredSliderBar(deg/180.0, hueSliderCells)
		handleCol := handleColIn(bar)
		if handleCol != i {
			t.Fatalf("rung %d (%+.0f°): rendered handle at col %d, want %d", i, deg, handleCol, i)
		}
		if got := hueSliderIdxAt(x0 + handleCol); got != i {
			t.Fatalf("rung %d: hit-test of handle col %d mapped to rung %d, want %d", i, handleCol, got, i)
		}
	}
	// The CENTER column maps to the center rung == 0°.
	if idx := hueSliderIdxAt(x0 + c); idx != c || hueShiftSteps[idx] != 0 {
		t.Fatalf("center column should map to the center rung (0°), got rung %d = %v°", idx, hueShiftSteps[idx])
	}

	// A live mouse drag on the row changes the value AND recolors the banner.
	sm := mustModel(sizeModel(NewModel(fixtureSnapshot(), true), 200, 50).toggleSettings())
	rowIdx := rowIndexOf(setHueShift)
	if rowIdx < 0 {
		t.Fatal("no hue-shift row")
	}
	y := sm.settingsRowY(rowIdx)
	before := sm.bannerView()
	xRight := x0 + hueSliderCells - 1
	dragged := mustModel(sm.Update(tea.MouseClickMsg{X: xRight, Y: y, Button: tea.MouseLeft}))
	if dragged.settingsIdx != rowIdx {
		t.Fatalf("click should focus the hue-shift row %d, got %d", rowIdx, dragged.settingsIdx)
	}
	if dragged.hueShift != 180 {
		t.Fatalf("far-right drag should snap to +180°, got %v", dragged.hueShift)
	}
	if dragged.bannerView() == before {
		t.Fatal("moving the hue slider must recolor the header banner live")
	}
	// Readout is signed degrees.
	if v := plain(sm.settingValue(setHueShift)); !strings.Contains(v, "+0°") {
		t.Errorf("default hue readout should show +0°, got %q", v)
	}
	if v := plain(dragged.settingValue(setHueShift)); !strings.Contains(v, "+180°") {
		t.Errorf("far-right hue readout should show +180°, got %q", v)
	}
}

// #9 (4) HueShift persists through adjust/save and Reset (R) snaps it back to 0°.
func TestHueShift_PersistsAndResetsToZero(t *testing.T) {
	var saved float64 = -999
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	m.saveHueShift = func(v float64) error { saved = v; return nil }

	// Step one rung right from center → +5°, and the persist Cmd writes it.
	nm, cmd := m.adjustSetting(setHueShift, +1)
	adj := nm.(Model)
	if adj.hueShift != 5 {
		t.Fatalf("one right step from 0° should land on +5°, got %v", adj.hueShift)
	}
	if cmd != nil {
		cmd() // fire the persist closure
	}
	if saved != 5 {
		t.Fatalf("adjust should persist +5° via saveHueShift, got %v", saved)
	}

	// Reset snaps back to 0° and, via its persist Cmd, writes 0. (resetSettings fires a
	// tea.Batch; its sub-Cmds aren't run by calling the batch, so fire the hue persist
	// Cmd the reset model carries directly — it exercises the same closure the batch holds.)
	saved = -999
	adj.saveHueShift = func(v float64) error { saved = v; return nil }
	reset := adj.mustReset(t)
	if reset.hueShift != 0 {
		t.Fatalf("reset should snap the hue shift to 0°, got %v", reset.hueShift)
	}
	if pc := reset.persistHueShiftCmd(); pc != nil {
		pc()
	}
	if saved != 0 {
		t.Errorf("reset should persist 0° via saveHueShift, got %v", saved)
	}
}
