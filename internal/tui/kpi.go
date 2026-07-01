package tui

import (
	"fmt"
	"math"
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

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

// ─── #6 Goal-Tracking KPI Bullet Graphs ─────────────────────────────────────
//
// The bullet block is a goal-tracking companion to (not a replacement of) the
// one-line kpiStrip above: each row is a compact bullet graph — faint
// good/warn/over band track, bright actual-value bar, and a target tick — that
// turns a bare KPI number into a performance-vs-goal readout without adding
// vertical space per KPI (one row each). kpiStrip keeps working untouched;
// integrate this block beneath it (see kpiBullets).

// kpiGoal pairs a KPI's row label with the bulletSpec that draws its graph.
type kpiGoal struct {
	label string
	spec  bulletSpec
}

// pctFmt / multFmt / scoreFmt are the value/target formatters for the default goals.
func pctFmt(v float64) string   { return fmt.Sprintf("%.0f%%", v) }
func multFmt(v float64) string  { return "×" + fmtMult(v) }
func scoreFmt(v float64) string { return fmt.Sprintf("%d", int(v+0.5)) }

// defaultKPIGoals derives the honest, snapshot-backed goal set for the bullet
// block. Every target is anchored in real data or a documented rubric threshold
// — never a fabricated budget — and a goal is omitted entirely when the snapshot
// cannot support it (no grade yet, no usage), so the block never invents a KPI.
// The set is intentionally a plain slice so an integrator can swap/extend it
// (e.g. a configured budget goal) without touching the renderer.
func defaultKPIGoals(s snapshot.Snapshot) []kpiGoal {
	var goals []kpiGoal
	totalTok := s.Windows.Total.Tokens.TotalTokens

	// Rating score → letter-grade bands (F/D..C < 60, up to B ~85, A above),
	// targeting a 90 (A-). Higher is better.
	if s.Rating.Grade != "" && s.Rating.Grade != "N/A" {
		goals = append(goals, kpiGoal{
			label: "rating",
			spec: bulletSpec{
				value: float64(s.Rating.Score), target: 90, max: 100,
				edge1: 0.60, edge2: 0.85, higherBetter: true, fmt: scoreFmt,
			},
		})
	}

	// Tokenomics × → target is the honest, reachable × from the next best action
	// (the same projected multiplier the bottom line nudges toward) when it beats
	// the current ×; otherwise the current × is already the tick. Higher is better.
	cur := s.Rating.TokenomicsMultiplier
	if cur > 0 {
		target := cur
		if s.NextBestAction.ProjectedMultiplier > cur {
			target = s.NextBestAction.ProjectedMultiplier
		}
		max := math.Max(cur, target) * 1.25
		if max < 2 {
			max = 2
		}
		goals = append(goals, kpiGoal{
			label: "tokenomics",
			spec: bulletSpec{
				value: cur, target: target, max: max,
				edge1: 0.34, edge2: 0.67, higherBetter: true, fmt: multFmt,
			},
		})
	}

	// Cache-hit share (tokens served from cache) → 60% target, a common cache
	// leverage goal. Higher is better.
	if totalTok > 0 {
		goals = append(goals, kpiGoal{
			label: "cache-hit",
			spec: bulletSpec{
				value: s.Savings.TokensSavedPct, target: 60, max: 100,
				edge1: 0.30, edge2: 0.60, higherBetter: true, fmt: pctFmt,
			},
		})

		// Wasted / recoverable spend share → keep under ~15%. Lower is better.
		goals = append(goals, kpiGoal{
			label: "wasted",
			spec: bulletSpec{
				value: s.WastedPct, target: 15, max: 100,
				edge1: 0.15, edge2: 0.35, higherBetter: false, fmt: pctFmt,
			},
		})
	}
	return goals
}

// kpiBullets renders the goal-tracking bullet block for the snapshot's default
// goals, one aligned row per KPI. Layout per row:
//
//	label      ░░████████┃░░░░░░░░░   value / tgt N
//
// It is width-responsive: with a positive width, each row is truncated
// ANSI-aware so a color-escape-laden line never overflows or wraps. It returns
// "" when there are no honest goals to show (e.g. a first run with no usage), so
// a caller can drop the block entirely. Pure function of the snapshot, so both
// the interactive header and the static dashboard can render an identical block.
func kpiBullets(s snapshot.Snapshot, width int) string {
	goals := defaultKPIGoals(s)
	if len(goals) == 0 {
		return ""
	}

	labelW := 0
	for _, g := range goals {
		if n := len([]rune(g.label)); n > labelW {
			labelW = n
		}
	}

	lines := make([]string, 0, len(goals))
	for _, g := range goals {
		_, trackStyled := renderBullet(g.spec)
		status := g.spec.bandStyle(g.spec.bandOf(g.spec.value / nonZero(g.spec.max)))

		label := g.label + strings.Repeat(" ", labelW-len([]rune(g.label)))
		valTxt := g.spec.fmt(g.spec.value)
		tgtTxt := " / tgt " + g.spec.fmt(g.spec.target)

		styled := dimStyle.Render(label) + " " + trackStyled + "  " +
			status.Render(valTxt) + dimStyle.Render(tgtTxt)
		if width > 0 {
			styled = ansi.Truncate(styled, width, "")
		}
		lines = append(lines, styled)
	}
	return strings.Join(lines, "\n")
}

// nonZero guards a divisor so value/max is never a divide-by-zero.
func nonZero(v float64) float64 {
	if v == 0 {
		return 1
	}
	return v
}

// ─── #8 Unit-Economics Normalizer ───────────────────────────────────────────

// unitEconStrip renders the normalized-efficiency strip: the absolute recent
// spend (the same 1M anchor kpiStrip leads with) followed by the normalized
// ratios — $/1M-tokens, $/session, $/active-day — so efficiency-over-time is
// legible beside raw spend. Ratios the snapshot cannot honestly support are
// omitted (no tokens, unknown session count, no active-day history); pass
// sessions <= 0 when the session count is unknown to drop $/session.
//
// Like kpiStrip it is width-responsive: it greedily keeps the leading segments
// that fit and truncates a lone oversized segment; width <= 0 means "no
// constraint" (the static/piped surface).
func unitEconStrip(s snapshot.Snapshot, sessions, width int) string {
	ue := computeUnitEcon(s, sessions)

	segs := []kpiSegment{
		kpiSeg("spend/1M", fmtUSD(monthlySpendUSD(s)), accentStyle),
	}
	if ue.hasPerMTok {
		segs = append(segs, kpiSeg("$/1M tok", fmtUSD(ue.perMTokUSD), valueStyle))
	}
	if ue.hasPerSession {
		segs = append(segs, kpiSeg("$/session", fmtUSD(ue.perSessionUSD), valueStyle))
	}
	if ue.hasPerActiveDay {
		segs = append(segs, kpiSeg("$/active-day", fmtUSD(ue.perActiveDayUSD), valueStyle))
	}

	const sep = "  ·  "
	var plainParts, styledParts []string
	plainLen := 0
	for i, sg := range segs {
		add := len([]rune(sg.plain))
		if i > 0 {
			add += len([]rune(sep))
		}
		if width > 0 && plainLen+add > width && len(plainParts) > 0 {
			break
		}
		plainParts = append(plainParts, sg.plain)
		styledParts = append(styledParts, sg.styled)
		plainLen += add
	}
	if width > 0 && plainLen > width {
		return dimStyle.Render(truncate(strings.Join(plainParts, sep), width))
	}
	return strings.Join(styledParts, kpiSepStyle.Render(sep))
}
