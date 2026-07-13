package main

import (
	"os"
	"strings"
	"testing"
)

// VAL-UI-CHART-TICKS: both kit axis renderers thin their ticks through ONE rule.
//
// The defect: wave C fixed the x-axis stride on LineChart (XLabels) but
// StackedBars kept printing a label for EVERY group. Spend's "Tokens by context
// section" windows 30 days, so it drew 30 dates on top of each other — an
// illegible smear directly beneath a correctly-strided LineChart on the same
// page. Two axis implementations, one of them wrong.
//
// The fix hoists the stride into `tickVisible(n)` and has both renderers call it,
// so they cannot drift apart again. This guard fails if StackedBars goes back to
// labelling every group, or if either renderer stops sharing the rule.
func TestV2ChartTickStride(t *testing.T) {
	const path = "../../web2/src/ui/chart.tsx"
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	chart := string(src)

	if !strings.Contains(chart, "export function tickVisible(") {
		t.Fatal("chart.tsx: tickVisible() is gone — the shared axis-stride rule (VAL-UI-CHART-TICKS) must stay")
	}

	// Both axes must go through it.
	xlabels := section(chart, "function XLabels(")
	if !strings.Contains(xlabels, "tickVisible(") {
		t.Error("chart.tsx: XLabels no longer strides through tickVisible()")
	}
	bars := section(chart, "export function StackedBars(")
	if !strings.Contains(bars, "tickVisible(") {
		t.Error("chart.tsx: StackedBars does not stride its group labels through tickVisible() — " +
			"a 30-day window will smear 30 dates into an unreadable band")
	}

	// The group tick must be CONDITIONAL. An unguarded <text> per group is the bug.
	if !strings.Contains(bars, "tickShown(gi) && (") {
		t.Error("chart.tsx: StackedBars draws a label for every group unconditionally — " +
			"the tick must be gated on the stride")
	}

	// ...and thinning must be VISUAL only: the sr-only table still carries every
	// group, or we would have traded a smear for missing data.
	if !strings.Contains(bars, "tableRows={groups.map(") {
		t.Error("chart.tsx: StackedBars' sr-only table must still enumerate EVERY group — " +
			"striding is a drawing concern, never a data one")
	}
}

// section returns the source from `head` up to the next top-level declaration, so
// an assertion about one component cannot accidentally match a sibling's body.
func section(src, head string) string {
	i := strings.Index(src, head)
	if i < 0 {
		return ""
	}
	body := src[i:]
	for _, next := range []string{"\nexport function ", "\nfunction "} {
		if end := strings.Index(body[1:], next); end >= 0 {
			body = body[:end+1]
		}
	}
	return body
}
