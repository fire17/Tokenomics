package tui

import (
	"strings"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/snapshot"
)

// kpiSepStyle draws the thin separator between KPI segments so the strip reads as
// one compact band of headline numbers rather than a list.
var kpiSepStyle = dimStyle

// kpiStrip renders the always-visible top-bar KPI strip: the handful of numbers
// that matter most from the snapshot (recent + lifetime spend, the compounding
// tokenomics multiplier, the rating grade, and the dollar value of tokens saved).
// It is a pure function of the snapshot so both the interactive header and the
// static dashboard render the identical strip. It is width-responsive: with a
// positive width it greedily keeps the leading segments that fit (dropping the
// trailing ones on a narrow terminal) and truncates a lone oversized segment;
// width <= 0 means "no constraint" (the static/piped surface).
func kpiStrip(s snapshot.Snapshot, width int) string {
	return kpiStripPreview(s, width, 0)
}

// kpiStripPreview is kpiStrip with an optional PROJECTED tokenomics multiplier
// (#47): when projMult exceeds the current ×, the tokenomics segment shows a
// projected-resolution arrow "×cur → ×proj" (the honest, projectable headline the
// user would reach by applying the current selection — the Projection panel's
// total). projMult <= current (0 for the static/piped surface) renders the plain
// current × as before. A projected letter GRADE is intentionally NOT previewed: the
// rating is a measured-usage rubric, not a function of the multiplier.
func kpiStripPreview(s snapshot.Snapshot, width int, projMult float64) string {
	grade := s.Rating.Grade
	if grade == "" {
		grade = "N/A"
	}

	// tokenomics × — when ≥1 rec is space-selected, show the projected-resolution
	// arrow "×cur → ×proj" with a dim "(if applied)" caveat (#47 Option A), keyed off
	// the SAME projected total as the Projection panel + banner preview. Reverts to
	// the plain current × when nothing's selected. The measured letter GRADE is
	// intentionally NOT previewed — it's a usage rubric, not a function of the ×.
	cur := s.Rating.TokenomicsMultiplier
	tokSeg := kpiSeg("tokenomics", "×"+fmtMult(cur), accentStyle)
	if projMult > cur {
		val := "×" + fmtMult(cur) + " → ×" + fmtMult(projMult)
		const caveat = " (if applied)"
		tokSeg = kpiSegment{
			plain:  "tokenomics " + val + caveat,
			styled: dimStyle.Render("tokenomics ") + accentStyle.Render(val) + dimStyle.Render(caveat),
		}
	}

	segs := []kpiSegment{
		kpiSeg("1M", fmtUSD(monthlySpendUSD(s)), accentStyle),
		kpiSeg("total", fmtUSD(s.Windows.Total.CostUSD), valueStyle),
		tokSeg,
		kpiSeg("rating", grade, gradeStyle(grade)),
		kpiSeg("saved", fmtUSD(s.Savings.TotalUSD), okStyle),
	}
	// The flat-plan subsidy (#27): plan-covered usage that would cost real $ at API
	// list prices but is effectively FREE under a subscription (e.g. Claude Max). Shown
	// only when a subsidized plan is actually detected (SubsidizedUSD > 0), and appended
	// at the trailing end so it is among the first to drop on a narrow terminal.
	if s.Savings.SubsidizedUSD > 0 {
		segs = append(segs, kpiSeg("subsidized", fmtUSD(s.Savings.SubsidizedUSD), okStyle))
	}

	const sep = "  ·  "
	var plainParts, styledParts []string
	plainLen := 0
	for i, sg := range segs {
		add := len([]rune(sg.plain))
		if i > 0 {
			add += len([]rune(sep))
		}
		// Once at least one segment is placed, stop before a segment that would
		// overflow the terminal width (the trailing KPIs are the least critical).
		if width > 0 && plainLen+add > width && len(plainParts) > 0 {
			break
		}
		plainParts = append(plainParts, sg.plain)
		styledParts = append(styledParts, sg.styled)
		plainLen += add
	}

	// A single segment wider than the whole terminal: fall back to a plain,
	// truncated line so the strip never wraps or overflows.
	if width > 0 && plainLen > width {
		return dimStyle.Render(truncate(strings.Join(plainParts, sep), width))
	}
	return strings.Join(styledParts, kpiSepStyle.Render(sep))
}

// kpiSegment is one KPI in both a plain form (for width measurement/truncation)
// and a styled form (dim label + colored value).
type kpiSegment struct{ plain, styled string }

// kpiSeg builds one "label value" KPI segment.
func kpiSeg(label, value string, valStyle lipgloss.Style) kpiSegment {
	return kpiSegment{
		plain:  label + " " + value,
		styled: dimStyle.Render(label+" ") + valStyle.Render(value),
	}
}
