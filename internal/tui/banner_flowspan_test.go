package tui

import (
	"math"
	"testing"
)

// bannerAtFlow renders the banner for a given color mode + band-width offset off a sized
// model with a fixed animation phase so animated modes are deterministic. Hue shift stays
// at 0 so this isolates the #10 flow-span behavior from the #9 hue rotation.
func bannerAtFlow(mode bannerColorMode, offset, phase float64) string {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	m.bannerColorMode = mode
	m.bandOff = offset
	m.animPhaseAcc = phase
	return m.bannerView()
}

// #10 (HARD IDENTITY): at offset 0 the flowSpan is exactly 1.0 (math.Pow(2,0)), so the
// SCROLL and WAVE banners are BYTE-IDENTICAL to a model whose band offset was never set —
// i.e. pixel-identical to today's FlowRamp-based render.
func TestFlowSpan_Offset0Identity(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	if m.bandOffset() != 0 {
		t.Fatalf("default Model must read as +0%% offset, got %v", m.bandOffset())
	}
	if m.flowSpan() != 1.0 {
		t.Fatalf("flowSpan at offset 0 must be exactly 1.0, got %v", m.flowSpan())
	}
	for _, tc := range []struct {
		name string
		mode bannerColorMode
	}{
		{"scroll", colorScroll},
		{"wave", colorWave},
	} {
		// A model that never touched the band offset (the pre-change baseline path).
		base := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
		base.bannerColorMode = tc.mode
		base.animPhaseAcc = 0.37
		want := base.bannerView()

		// Explicitly setting offset 0 must be byte-identical.
		if got := bannerAtFlow(tc.mode, 0, 0.37); got != want {
			t.Fatalf("%s: offset-0 flow banner must be byte-identical to the un-offset render", tc.name)
		}
	}
}

// #10: hue-cycle (a single uniform hue) is band-width-AGNOSTIC — the offset must not
// change it, since its flow does not sweep the hue arc.
func TestFlowSpan_HueCycleUnaffected(t *testing.T) {
	base := bannerAtFlow(colorHueCycle, 0, 0.42)
	off := bannerAtFlow(colorHueCycle, +2, 0.42)
	if base != off {
		t.Error("hue-cycle must stay band-width-agnostic (offset must not recolor it)")
	}
}

// #10: a nonzero band-width offset CHANGES the scroll and wave banner colors (the swept
// hue arc widens/narrows). The plain (ANSI-stripped) glyphs stay identical — only color.
func TestFlowSpan_NonzeroChangesScrollAndWave(t *testing.T) {
	const phase = 0.42
	for _, tc := range []struct {
		name string
		mode bannerColorMode
	}{
		{"scroll", colorScroll},
		{"wave", colorWave},
	} {
		base := bannerAtFlow(tc.mode, 0, phase)
		for _, off := range []float64{-2, +2} {
			shifted := bannerAtFlow(tc.mode, off, phase)
			if base == shifted {
				t.Errorf("%s: offset %+g must recolor the flow banner", tc.name, off)
			}
			if plain(base) != plain(shifted) {
				t.Errorf("%s: band offset must change color only, not the glyphs", tc.name)
			}
		}
	}
}

// #10: the span mapping is span = 2^offset — narrower (<1) below center, wider (>1)
// above — and exactly 1.0 at center.
func TestFlowSpan_Mapping(t *testing.T) {
	m := sizeModel(NewModel(fixtureSnapshot(), true), 120, 40)
	for _, tc := range []struct {
		off, want float64
	}{
		{0, 1.0},
		{+1, 2.0},
		{-1, 0.5},
		{+3, 8.0},
		{-3, 0.125},
	} {
		m.bandOff = tc.off
		if got := m.flowSpan(); math.Abs(got-tc.want) > 1e-12 {
			t.Errorf("flowSpan(offset=%g) = %v, want %v", tc.off, got, tc.want)
		}
	}
}
