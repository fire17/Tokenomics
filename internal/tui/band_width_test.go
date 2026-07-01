package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/gradient"
)

// #52 (HARD INVARIANT): at +0% offset the static banner is PIXEL-IDENTICAL to the
// pre-change gradientText(plain, gradFrom, gradTo). A zero-value Model's bandWidth
// defaults to NarrowBandWidth ⇒ bandOffset()==0 ⇒ spreadEndpoints returns the literal
// endpoints ⇒ byte-for-byte identical output.
func TestStaticBanner_Offset0Identity(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	if m.bandOffset() != 0 {
		t.Fatalf("default Model must read as +0%%, got offset %v", m.bandOffset())
	}
	plainB := bannerComposePlain(m.bannerFont, m.dottedI, m.prefixIdx)
	want := gradientText(plainB, gradFrom, gradTo) // legacy output
	if got := m.bannerStatic(plainB); got != want {
		t.Fatal("offset 0 static banner must be pixel-identical to legacy gradientText")
	}
	if m.bannerView() != want {
		t.Fatal("static bannerView at +0% must equal legacy gradientText")
	}
}

// #52: a negative offset COMPRESSES the static endpoint hue spread (colors closer);
// a positive offset EXPANDS it (colors farther). Measured as the RGB distance between
// the two spread endpoints vs the identity distance at +0%.
func TestSpreadEndpoints_CompressAndExpand(t *testing.T) {
	dist := func(f float64) float64 {
		a, b := spreadEndpoints(f)
		ar, ag, ab := colorRGB(a)
		br, bg, bb := colorRGB(b)
		dr, dg, db := ar-br, ag-bg, ab-bb
		return dr*dr + dg*dg + db*db
	}
	base := dist(0)
	if narrow := dist(-0.5); !(narrow < base) {
		t.Errorf("negative offset should COMPRESS the spread: %v !< %v", narrow, base)
	}
	if wide := dist(+0.5); !(wide > base) {
		t.Errorf("positive offset should EXPAND the spread: %v !> %v", wide, base)
	}
	// f=0 must return the literal endpoints (identity).
	if a, b := spreadEndpoints(0); a != gradFrom || b != gradTo {
		t.Error("spreadEndpoints(0) must return the literal gradFrom/gradTo")
	}
}

// #52: the DYNAMIC band width at offset 0 is exactly gradient.NarrowBandWidth, and the
// default Model feeds that width into the dynamic path.
func TestDynamicBandWidth_Offset0IsNarrow(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	if m.effectiveBandWidth() != gradient.NarrowBandWidth {
		t.Fatalf("default effectiveBandWidth = %v, want NarrowBandWidth %v", m.effectiveBandWidth(), gradient.NarrowBandWidth)
	}
	if gradient.WidthForOffset(m.bandOffset()) != gradient.NarrowBandWidth {
		t.Fatal("dynamic width at offset 0 must be exactly NarrowBandWidth")
	}
}

// #52: the CENTERED band-width slider renders the handle in the MIDDLE cell at +0%.
func TestCenteredSlider_HandleAtCenterAtZero(t *testing.T) {
	bar := []rune(plain(centeredSliderBar(0, settingsSliderCells)))
	c := (settingsSliderCells - 1) / 2
	if len(bar) != settingsSliderCells {
		t.Fatalf("centered slider width = %d, want %d cells", len(bar), settingsSliderCells)
	}
	if bar[c] != '●' {
		t.Fatalf("at +0%% the handle should sit at center cell %d, got %q (bar=%q)", c, string(bar[c]), string(bar))
	}
	// Negative offset moves the handle LEFT of center, positive moves it RIGHT.
	left := []rune(plain(centeredSliderBar(-1, settingsSliderCells)))
	right := []rune(plain(centeredSliderBar(+1, settingsSliderCells)))
	if left[0] != '●' {
		t.Errorf("f=-1 handle should sit at the far-left cell, got %q", string(left[0]))
	}
	if right[len(right)-1] != '●' {
		t.Errorf("f=+1 handle should sit at the far-right cell, got %q", string(right[len(right)-1]))
	}
}

// #52: a mouse drag on the band-width slider changes the persisted value AND recolors
// the rendered (static-mode) banner in realtime.
func TestSettingsMouse_BandWidthDragRecolorsBanner(t *testing.T) {
	m := mustModel(sizeModel(NewModel(fixtureSnapshot(), true), 100, 40).toggleSettings())
	if m.bannerColorMode != colorStatic {
		t.Fatalf("expected the default static color mode, got %s", bannerColorModeName(m.bannerColorMode))
	}
	row := rowIndexOf(setBandWidth)
	if row < 0 {
		t.Fatal("no band-width row")
	}
	y := m.settingsRowY(row)
	before := m.bannerView()

	// Click the far-RIGHT of the track → the max (+100%) offset, the widest spread.
	xRight := settingsTrackX0() + settingsSliderCells - 1
	dragged := mustModel(m.Update(tea.MouseClickMsg{X: xRight, Y: y, Button: tea.MouseLeft}))
	if dragged.settingsIdx != row {
		t.Fatalf("click should focus the band-width row %d, got %d", row, dragged.settingsIdx)
	}
	if dragged.bandWidth == m.effectiveBandWidth() {
		t.Fatal("far-right drag should change the persisted band width")
	}
	if dragged.bandOffset() <= 0 {
		t.Errorf("far-right drag should yield a positive (farther) offset, got %v", dragged.bandOffset())
	}
	if dragged.bannerView() == before {
		t.Fatal("moving the band-width slider must recolor the STATIC header banner live")
	}

	// Drag back to the far-LEFT → the min (-100%) offset, compressing the spread.
	left := mustModel(dragged.Update(tea.MouseMotionMsg{X: settingsTrackX0(), Y: y, Button: tea.MouseLeft}))
	if left.bandOffset() >= 0 {
		t.Errorf("far-left drag should yield a negative (closer) offset, got %v", left.bandOffset())
	}
	if left.bannerView() == dragged.bannerView() {
		t.Fatal("dragging from far-right to far-left must recolor the banner again")
	}
	// Sanity: the readout is a signed percent.
	if v := m.settingValue(setBandWidth); !strings.Contains(plain(v), "+0%") {
		t.Errorf("default band-width readout should show +0%%, got %q", plain(v))
	}
}

// #52: Reset snaps the band-width control back to CENTER (+0%).
func TestBandWidth_ResetSnapsToCenter(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	m.bandWidth = gradient.WidthForOffset(+0.75) // move it off-center
	reset := mustModel(m.resetSettings())
	if reset.bandOffset() != 0 {
		t.Fatalf("reset should snap the band width to +0%% (center), got offset %v", reset.bandOffset())
	}
	if reset.effectiveBandWidth() != gradient.NarrowBandWidth {
		t.Errorf("reset width = %v, want NarrowBandWidth %v", reset.effectiveBandWidth(), gradient.NarrowBandWidth)
	}
}
