package tui

import (
	"strings"
	"testing"
)

// enterCompareModel is a small helper that opens the compare view and returns the
// resulting Model value.
func enterCompareModel(t *testing.T) Model {
	t.Helper()
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 160, 45
	tm, _ := m.enterCompare()
	return tm.(Model)
}

// VAL-COMPARE-DELTA-001: each column reports a $ and token delta plus an
// annualized projection versus the CURRENT column; the CURRENT column itself is
// the reference (delta 0).
func TestCompareDelta_ReferenceAndSigns(t *testing.T) {
	m := enterCompareModel(t)
	// Default columns: [0 optimizations, CURRENT, mock 1].

	// The CURRENT column is the reference.
	if d := m.columnDelta(1); !d.isCurrent {
		t.Errorf("column 1 should be the CURRENT reference, got %+v", d)
	}

	// The "0 optimizations" column has a LOWER multiplier than CURRENT, so moving
	// to it costs more → a negative monthly delta.
	zero := m.columnDelta(0)
	if !zero.hasData || zero.monthlyUSD >= 0 {
		t.Errorf("0-optimizations column should show a negative (costs-more) delta, got %+v", zero)
	}

	// Add an all-on (max) column: higher multiplier than CURRENT → positive saving,
	// and the annualized figure is exactly 12× the monthly one.
	m = m.addMockColumn(true)
	allOn := m.columnDelta(len(m.columns) - 1)
	if !allOn.hasData || allOn.monthlyUSD <= 0 {
		t.Fatalf("all-on column should show a positive monthly saving, got %+v", allOn)
	}
	if got, want := allOn.annualUSD, allOn.monthlyUSD*12; got != want {
		t.Errorf("annualized = %.4f, want 12×monthly = %.4f", got, want)
	}
	if allOn.tokens <= 0 {
		t.Errorf("all-on column should show a positive token delta, got %.2f", allOn.tokens)
	}
}

// VAL-COMPARE-DELTA-001: the compare view renders the delta block (Δ vs current,
// /mo, /yr, tok) and flags it as an estimate.
func TestCompareDelta_RenderedInView(t *testing.T) {
	m := enterCompareModel(t)
	m = m.addMockColumn(true)
	frame := plain(m.compareView())
	for _, want := range []string{"Δ vs current (est)", "/mo", "/yr", "tok", "reference"} {
		if !strings.Contains(frame, want) {
			t.Errorf("compare view missing %q in:\n%s", want, frame)
		}
	}
}

// VAL-COMPARE-DELTA-001: signed formatters carry an explicit +/− direction.
func TestSignedFormatters(t *testing.T) {
	if got := signedUSD(1.18); got != "+$1.18" {
		t.Errorf("signedUSD(1.18) = %q, want +$1.18", got)
	}
	if got := signedUSD(-0.65); got != "-$0.65" {
		t.Errorf("signedUSD(-0.65) = %q, want -$0.65", got)
	}
	if got := signedTokens(12_300_000); got != "+12.3M" {
		t.Errorf("signedTokens(12.3M) = %q, want +12.3M", got)
	}
	if got := signedTokens(-12_300_000); got != "-12.3M" {
		t.Errorf("signedTokens(-12.3M) = %q, want -12.3M", got)
	}
}

// VAL-COMPARE-DELTA-001: with no spend the delta block degrades to a note rather
// than misleading zeros.
func TestCompareDelta_NoSpendGraceful(t *testing.T) {
	s := fixtureSnapshot()
	s.Windows.Month.CostUSD = 0
	s.Windows.Total.CostUSD = 0
	m := NewModel(s, true)
	m.width, m.height = 160, 45
	tm, _ := m.enterCompare()
	m = tm.(Model)
	if d := m.columnDelta(0); d.hasData {
		t.Errorf("no-spend column should report hasData=false, got %+v", d)
	}
	if !strings.Contains(plain(m.compareView()), "no spend data") {
		t.Error("compare view should note the absence of spend data")
	}
}
