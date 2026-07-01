package tui

import (
	"strings"
	"testing"
)

// #27: the subsidized-$ KPI appears in the top-bar strip only when a subsidy is
// actually detected (SubsidizedUSD > 0), and is absent otherwise.
func TestKPI_SubsidizedSegment(t *testing.T) {
	s := fixtureSnapshot()

	s.Savings.SubsidizedUSD = 0
	if strings.Contains(plain(kpiStrip(s, 0)), "subsidized") {
		t.Error("no subsidy (SubsidizedUSD=0) should not render a subsidized KPI")
	}

	s.Savings.SubsidizedUSD = 380.41
	strip := plain(kpiStrip(s, 0))
	if !strings.Contains(strip, "subsidized") {
		t.Errorf("SubsidizedUSD>0 should render the subsidized KPI, got: %q", strip)
	}
	if !strings.Contains(strip, "$380.41") {
		t.Errorf("subsidized KPI should show the $ value, got: %q", strip)
	}
}

// #4 alignment: the value-mode status line and the pinned Projection panel show the
// IDENTICAL projected $/mo (both read the shared projectionDelta). #5: mode-2
// "wasted" reads snapshot.WastedPct, not 100−rating.Score.
func TestStatusValue_MatchesProjectionPanel(t *testing.T) {
	m := sizeModel(NewModel(menuFixtureSnapshot(), true), 160, 40)
	m.snap.WastedPct = 42 // distinct from 100 − Score so the source is unambiguous
	m.view = viewMenu
	m.selected = map[string]bool{"auto-compaction": true} // a not-yet-active rec

	_, _, savings, ok := m.projectionDelta()
	if !ok || savings <= 0 {
		t.Fatalf("expected a positive projected saving, got ok=%v savings=%v", ok, savings)
	}
	want := fmtUSD(savings) + "/mo"

	status := plain(m.statusLiveValue())
	panel := plain(m.projectionView())
	if !strings.Contains(status, want) {
		t.Errorf("status line %q missing the shared $/mo %q", status, want)
	}
	if !strings.Contains(panel, want) {
		t.Errorf("projection panel %q missing the shared $/mo %q", panel, want)
	}

	// mode-2 wasted reads WastedPct (42), not 100−Score.
	if !strings.Contains(status, "42% wasted") {
		t.Errorf("status line should show WastedPct (42%% wasted), got %q", status)
	}
}

// guard: the shared projectionDelta is false with nothing selected-to-add.
func TestProjectionDelta_EmptyWhenNothingSelected(t *testing.T) {
	m := NewModel(menuFixtureSnapshot(), true)
	if _, _, _, ok := m.projectionDelta(); ok {
		t.Error("projectionDelta should be !ok with no selection")
	}
}
