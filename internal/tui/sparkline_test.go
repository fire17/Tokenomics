package tui

import (
	"strings"
	"testing"

	"tokenomics/internal/core/snapshot"
)

// VAL-SPARKLINE-001: sparkline maps values onto the low→high ramp, the max value
// hits the tallest glyph and a zero the shortest, and an all-zero series is a flat
// baseline (never a crash or empty string).
func TestSparkline_RampMapping(t *testing.T) {
	got := sparkline([]float64{0, 50, 100})
	r := []rune(got)
	if len(r) != 3 {
		t.Fatalf("sparkline length = %d, want 3 (%q)", len(r), got)
	}
	if r[0] != sparkChars[0] {
		t.Errorf("min value should map to the shortest bar, got %q", string(r[0]))
	}
	if r[2] != sparkChars[len(sparkChars)-1] {
		t.Errorf("max value should map to the tallest bar, got %q", string(r[2]))
	}
	if flat := sparkline([]float64{0, 0, 0}); flat != strings.Repeat(string(sparkChars[0]), 3) {
		t.Errorf("all-zero series should be a flat baseline, got %q", flat)
	}
	if sparkline(nil) != "" {
		t.Error("empty series should render empty")
	}
}

// VAL-SPARKLINE-001: the usage panel renders the daily trend (tokens + cost
// sparklines with min–max ranges) from the snapshot's DailySeries.
func TestSparklineTrend_InUsagePanel(t *testing.T) {
	out := plain(Dashboard(fixtureSnapshot()))
	for _, want := range []string{"trend (daily)", "tokens", "cost"} {
		if !strings.Contains(out, want) {
			t.Errorf("usage panel missing %q", want)
		}
	}
	// The sparkline glyphs actually render.
	if !strings.ContainsAny(out, string(sparkChars)) {
		t.Error("usage panel should contain sparkline glyphs")
	}
}

// VAL-SPARKLINE-001: fewer than two days of usage degrades to a note, and an
// absent series omits the section entirely.
func TestSparklineTrend_Degrades(t *testing.T) {
	// One day of usage → note.
	one := snapshot.Snapshot{DailySeries: []snapshot.DailyPoint{
		{Date: "2026-06-30", Tokens: 0, CostUSD: 0},
		{Date: "2026-07-01", Tokens: 10_000, CostUSD: 0.5},
	}}
	if got := sparklineTrend(one); !strings.Contains(plain(got), "insufficient daily history") {
		t.Errorf("single-day series should degrade to a note, got %q", plain(got))
	}
	// No series → empty (section omitted).
	if got := sparklineTrend(snapshot.Snapshot{}); got != "" {
		t.Errorf("absent series should render empty, got %q", got)
	}
}
