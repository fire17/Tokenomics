package tui

import (
	"fmt"
	"strings"

	"tokenomics/internal/core/snapshot"
)

// sparkChars is the low→high unicode ramp used for inline sparklines. Index 0 is
// the shortest bar; the highest value maps to the tallest. It degrades cleanly on
// terminals without the glyphs (they render as boxes but the shape still reads).
var sparkChars = []rune("▁▂▃▄▅▆▇█")

// sparkline renders vals as an inline unicode sparkline, scaling each value to the
// ramp by its share of the maximum. An all-zero (or empty) series renders as a
// flat baseline so the caller never has to special-case it.
func sparkline(vals []float64) string {
	if len(vals) == 0 {
		return ""
	}
	max := 0.0
	for _, v := range vals {
		if v > max {
			max = v
		}
	}
	if max <= 0 {
		return strings.Repeat(string(sparkChars[0]), len(vals))
	}
	var b strings.Builder
	for _, v := range vals {
		idx := int(v/max*float64(len(sparkChars)-1) + 0.5)
		if idx < 0 {
			idx = 0
		}
		if idx >= len(sparkChars) {
			idx = len(sparkChars) - 1
		}
		b.WriteRune(sparkChars[idx])
	}
	return b.String()
}

// sparklineTrend renders the trailing daily usage trend from the snapshot's
// DailySeries: an inline tokens sparkline and a cost sparkline, each annotated
// with its min–max range. It degrades gracefully to a dim note when there are
// fewer than two days of actual usage (a sparkline needs at least two points of
// signal to mean anything). Returns "" when the series is absent entirely so the
// usage panel simply omits the section on the empty/first-run state.
func sparklineTrend(s snapshot.Snapshot) string {
	days := s.DailySeries
	if len(days) == 0 {
		return ""
	}

	toks := make([]float64, len(days))
	costs := make([]float64, len(days))
	nonzero := 0
	var tokMax int64
	var costMaxUSD, costMinUSD float64
	tokMin := int64(-1)
	costMinUSD = -1
	for i, d := range days {
		toks[i] = float64(d.Tokens)
		costs[i] = d.CostUSD
		if d.Tokens > 0 {
			nonzero++
			if tokMin < 0 || d.Tokens < tokMin {
				tokMin = d.Tokens
			}
			if d.Tokens > tokMax {
				tokMax = d.Tokens
			}
			if costMinUSD < 0 || d.CostUSD < costMinUSD {
				costMinUSD = d.CostUSD
			}
			if d.CostUSD > costMaxUSD {
				costMaxUSD = d.CostUSD
			}
		}
	}

	if nonzero < 2 {
		return "  " + dimStyle.Render(fmt.Sprintf("trend: insufficient daily history (need ≥2 days of usage, have %d)", nonzero))
	}
	if tokMin < 0 {
		tokMin = 0
	}
	if costMinUSD < 0 {
		costMinUSD = 0
	}

	span := fmt.Sprintf("%dd", len(days))
	tokRange := dimStyle.Render(fmt.Sprintf("%s–%s", fmtTokens(tokMin), fmtTokens(tokMax)))
	costRange := dimStyle.Render(fmt.Sprintf("%s–%s", fmtUSD(costMinUSD), fmtUSD(costMaxUSD)))

	var b strings.Builder
	fmt.Fprintf(&b, "  %s %s  %s\n", dimStyle.Render(span+" tokens"), accentStyle.Render(sparkline(toks)), tokRange)
	fmt.Fprintf(&b, "  %s %s  %s", dimStyle.Render(span+" cost  "), okStyle.Render(sparkline(costs)), costRange)
	return b.String()
}
