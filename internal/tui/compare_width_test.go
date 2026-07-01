package tui

import "testing"

// #51: the compare view spreads its N columns to fill the terminal width, clamped
// to [compareColInner, compareColMax], and never overflows the terminal.
func TestCompare_InnerWidthFillsAndClamps(t *testing.T) {
	// width==0 (piped/static) and narrow terminals fall back to the fixed minimum.
	if got := compareInnerWidth(0, 4); got != compareColInner {
		t.Errorf("width 0 should give the min %d, got %d", compareColInner, got)
	}
	if got := compareInnerWidth(40, 4); got != compareColInner {
		t.Errorf("narrow width should clamp up to the min %d, got %d", compareColInner, got)
	}

	// A wide terminal widens the columns beyond the min, and the N boxes (each +4
	// chrome) must never overflow the terminal.
	const wide = 240
	inner := compareInnerWidth(wide, 4)
	if inner <= compareColInner {
		t.Errorf("wide terminal should widen columns beyond %d, got %d", compareColInner, inner)
	}
	if total := 4 * (inner + 4); total > wide {
		t.Errorf("4 columns at inner %d (=%d rendered) overflow the %d-col terminal", inner, total, wide)
	}

	// A very wide terminal clamps to the max so columns never become absurdly sparse.
	if got := compareInnerWidth(4000, 2); got != compareColMax {
		t.Errorf("very wide should clamp to the max %d, got %d", compareColMax, got)
	}
}
