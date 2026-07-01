package tui

import (
	"strings"
	"testing"
)

// sliderGlyphs are the runes that can appear on a rendered slider TRACK (filled,
// empty, handle, or the centered-bar tick). Used to assert a track cell is present at
// a given column.
const sliderGlyphs = "●━─┼"

// handleColIn returns the column (rune index) of the handle (●) within a rendered
// (ANSI-stripped) slider bar, or -1 if none.
func handleColIn(bar string) int {
	for i, r := range []rune(plain(bar)) {
		if r == '●' {
			return i
		}
	}
	return -1
}

// #8 (A): band-width mouse ROUND-TRIP. With the track rendered FIRST (no "closer "
// prefix), the rendered handle column for a given offset rung EQUALS the hit-test
// column that maps back to that rung, and the CENTER column maps to the center rung
// (offset 0). No right-offset.
func TestBandWidth_MouseRoundTrip(t *testing.T) {
	c := (settingsSliderCells - 1) / 2 // center column / rung index
	for i, off := range bandOffsetSteps {
		// Rendered handle column (relative to the track's first cell) for this offset.
		bar := centeredSliderBar(off/3.0, settingsSliderCells)
		handleCol := handleColIn(bar)
		if handleCol != i {
			t.Fatalf("rung %d (offset %+.2f): rendered handle at col %d, want %d", i, off, handleCol, i)
		}
		// Hit-test the ABSOLUTE column of that handle → must map back to the same rung.
		gotIdx := settingsSliderIdxAt(settingsTrackX0()+handleCol, len(bandOffsetSteps))
		if gotIdx != i {
			t.Fatalf("rung %d: hit-test of handle col %d mapped to rung %d (offset %+.2f), want %d",
				i, handleCol, gotIdx, bandOffsetSteps[gotIdx], i)
		}
	}
	// The CENTER column maps to the center rung == offset 0.
	if idx := settingsSliderIdxAt(settingsTrackX0()+c, len(bandOffsetSteps)); idx != c || bandOffsetSteps[idx] != 0 {
		t.Fatalf("center column should map to center rung (offset 0), got rung %d offset %v", idx, bandOffsetSteps[idx])
	}
}

// #8 (A/D): all THREE slider tracks (anim speed, band width, watch) start at the SAME
// column — settingsTrackX0() — in the rendered settings view. This asserts the
// band-width row's track begins at the aligned column (no leading "closer " prefix).
func TestSettingsSliders_TracksAligned(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	x0 := settingsTrackX0()
	lines := strings.Split(plain(m.settingsView()), "\n")

	rowLine := func(label string) string {
		for _, ln := range lines {
			runes := []rune(ln)
			// label sits after box border+pad (2) + cursor (2) = column 4.
			if len(runes) >= 4+len(label) && strings.HasPrefix(strings.TrimSpace(string(runes[4:])), label) {
				return ln
			}
		}
		return ""
	}

	for _, label := range []string{"Anim speed", "Band width", "Refresh every"} {
		ln := rowLine(label)
		if ln == "" {
			t.Fatalf("could not find rendered row %q", label)
		}
		runes := []rune(ln)
		if len(runes) <= x0 {
			t.Fatalf("row %q too short (%d) to reach track column %d", label, len(runes), x0)
		}
		if !strings.ContainsRune(sliderGlyphs, runes[x0]) {
			t.Fatalf("row %q: expected a slider TRACK glyph at aligned column %d, got %q (line=%q)",
				label, x0, string(runes[x0]), ln)
		}
		// The band-width row must NOT carry the old leading "closer" hint before the track.
		if label == "Band width" && strings.Contains(string(runes[:x0]), "closer") {
			t.Fatalf("band-width row still has a leading \"closer\" prefix shifting the track: %q", ln)
		}
	}
}

// #8 (B): the offset spans the full ±3 range and the readout reads up to ±300%.
func TestBandWidth_RangeSpansPlusMinus300(t *testing.T) {
	if bandOffsetSteps[0] != -3 || bandOffsetSteps[len(bandOffsetSteps)-1] != 3 {
		t.Fatalf("offset ladder must span [-3,+3], got [%v,%v]", bandOffsetSteps[0], bandOffsetSteps[len(bandOffsetSteps)-1])
	}
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	m.bandOff = 3
	if v := plain(m.settingValue(setBandWidth)); !strings.Contains(v, "+300%") {
		t.Errorf("offset +3 readout should show +300%%, got %q", v)
	}
	m.bandOff = -3
	if v := plain(m.settingValue(setBandWidth)); !strings.Contains(v, "-300%") {
		t.Errorf("offset -3 readout should show -300%%, got %q", v)
	}
}

// #8 (C): the anim-speed ladder clamps to [0.01,10] and 1.0 is a REAL rung.
func TestAnimSpeed_RangeAndUnityRung(t *testing.T) {
	if animSpeedSteps[0] != 0.01 || animSpeedSteps[len(animSpeedSteps)-1] != 10.0 {
		t.Fatalf("anim ladder must span [0.01,10], got [%v,%v]", animSpeedSteps[0], animSpeedSteps[len(animSpeedSteps)-1])
	}
	hasUnity := false
	for _, s := range animSpeedSteps {
		if s == 1.0 {
			hasUnity = true
		}
	}
	if !hasUnity {
		t.Fatal("anim ladder must include 1.0 EXACTLY as a real rung")
	}
	// nearest-rung to exactly 1.0 must BE 1.0.
	if got := animSpeedSteps[nearestFloatIdx(animSpeedSteps, 1.0)]; got != 1.0 {
		t.Errorf("nearest rung to 1.0 = %v, want 1.0", got)
	}
	if got := (Model{animSpeed: 0.0001}).effAnimSpeed(); got != animSpeedMin {
		t.Errorf("effAnimSpeed(tiny) = %v, want clamp to %v", got, animSpeedMin)
	}
	if got := (Model{animSpeed: 1000}).effAnimSpeed(); got != animSpeedMax {
		t.Errorf("effAnimSpeed(huge) = %v, want clamp to %v", got, animSpeedMax)
	}
}
