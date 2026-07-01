package tui

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"tokenomics/internal/core/snapshot"
)

// ux_jumpnav.go implements UX backlog item #1 — "Jump-to-Next-Actionable"
// (n / N). It turns the dense dashboard into a guided tour of exactly the levers
// that move spend: it ranks the highest-$-impact, not-yet-active recommendations
// together with the biggest cost anomalies in the daily series, exposes that as
// one ordered target list, and provides a cursor-cycle helper so the integrator
// can bind n (forward) / N (backward) to walk the list.
//
// This file owns ONLY the ranking + cursor + render logic. It computes no
// economics of its own beyond a self-contained, honest per-rec $ estimate
// derived from the multiplier already in the snapshot; it reads the snapshot the
// core assembled and never mutates it. The integrator wires the cursor into a
// keybinding and uses each target's RecIndex / Date to move the real focus (see
// the integration note in the task result).

// JumpKind distinguishes the two things a jump target can point at: an
// actionable recommendation the user hasn't adopted yet, or an anomalous
// (unusually expensive) day in the trailing cost series.
type JumpKind int

const (
	// JumpRec is a not-yet-active recommendation, ranked by estimated $ impact.
	JumpRec JumpKind = iota
	// JumpAnomaly is a spike day in the daily cost series, ranked by its excess $
	// over the typical day.
	JumpAnomaly
)

// JumpTarget is one entry in the ordered "what matters" list. It is a pure data
// descriptor: the render helper here draws it, and the integrator uses RecKey /
// RecIndex (for a rec) or Date (for an anomaly) to move the real UI focus when
// the cursor lands on it.
type JumpTarget struct {
	Kind JumpKind
	// ImpactUSD is the ranking key: for a rec, the estimated monthly $ it would
	// recover; for an anomaly, the day's excess $ above the typical day. Higher
	// sorts first. It is 0 when spend can't be priced (e.g. no measured monthly
	// spend), in which case recs still order by Weight as a tiebreak.
	ImpactUSD float64
	// Weight is a secondary, always-present ranking signal (a rec's effective
	// multiplier; an anomaly's z-score) used to order targets whose ImpactUSD is
	// equal or zero, so the list is still meaningfully sorted with no priced spend.
	Weight float64

	// Label is a short headline for the target (rec title / "spike DATE").
	Label string
	// Detail is a one-line "why it's here" annotation ($ estimate + context).
	Detail string

	// RecKey / RecIndex identify the catalog recommendation for a JumpRec target:
	// RecKey is the catalog ID and RecIndex is its position in snap.Catalog, so the
	// integrator can jump the menu cursor straight to it (RecIndex is -1 for an
	// anomaly).
	RecKey   string
	RecIndex int
	// Date is the YYYY-MM-DD day for a JumpAnomaly target ("" for a rec), so the
	// integrator can mark/scroll the sparkline to it.
	Date string
}

// anomalyZThreshold is the z-score above which a day counts as a cost anomaly.
// 1.5σ is a deliberately modest bar: it surfaces genuinely elevated days without
// flagging normal variance, and only fires once there are enough active days to
// make a mean meaningful (see BuildJumpTargets).
const anomalyZThreshold = 1.5

// minAnomalyDays is the fewest nonzero-cost days required before anomaly
// detection runs at all — below this a "spike" is just noise on a tiny sample.
const minAnomalyDays = 4

// BuildJumpTargets ranks the levers that move spend into a single ordered list,
// most impactful first. It draws from two sources already in the snapshot:
//
//   - not-yet-active recommendations, scored by an estimated monthly $ recovery
//     (monthly spend × (1 − 1/effective_multiplier)); and
//   - anomalous days in the trailing daily cost series, scored by how many $ they
//     ran above the typical active day (z-score ≥ anomalyZThreshold).
//
// It is a pure function of the snapshot (no I/O, no mutation) so both interactive
// and static surfaces can build the identical list. The result is empty when
// there is nothing actionable — every rec is already active and no day is
// anomalous — which is the honest "you're on top of it" state.
func BuildJumpTargets(s snapshot.Snapshot) []JumpTarget {
	targets := make([]JumpTarget, 0, len(s.Catalog))
	targets = append(targets, rankedRecTargets(s)...)
	targets = append(targets, rankedAnomalyTargets(s)...)

	// Sort most-impactful first. Priced $ impact dominates; Weight breaks ties
	// (and orders the whole list when spend can't be priced). The sort is stable so
	// equal targets keep their source order (recs before anomalies).
	sort.SliceStable(targets, func(i, j int) bool {
		a, b := targets[i], targets[j]
		if a.ImpactUSD != b.ImpactUSD {
			return a.ImpactUSD > b.ImpactUSD
		}
		return a.Weight > b.Weight
	})
	return targets
}

// rankedRecTargets turns every not-yet-active recommendation with a real
// (>1) multiplier into a jump target, estimating its standalone monthly $ impact.
func rankedRecTargets(s snapshot.Snapshot) []JumpTarget {
	monthly := monthlySpendUSD(s)
	out := make([]JumpTarget, 0, len(s.Catalog))
	for i, rec := range s.Catalog {
		if rec.Present {
			continue // already active — not actionable
		}
		mult := rec.EffectiveMultiplier
		if mult <= 1 {
			continue // no projectable upside
		}
		// Standalone estimate: the share of current monthly spend this lever's
		// multiplier would recover on its own. Honest and self-contained (it does
		// not model compounding across recs — that's the Projection panel's job).
		impact := monthly * (1 - 1/mult)
		if impact < 0 {
			impact = 0
		}

		title := rec.Title
		if title == "" {
			title = rec.ID
		}
		detail := "×" + fmtMult(mult) + " lever"
		if impact > 0 {
			detail = "~" + fmtUSD(impact) + "/mo recoverable · ×" + fmtMult(mult)
		}
		out = append(out, JumpTarget{
			Kind:      JumpRec,
			ImpactUSD: impact,
			Weight:    mult,
			Label:     title,
			Detail:    detail,
			RecKey:    rec.ID,
			RecIndex:  i,
		})
	}
	return out
}

// rankedAnomalyTargets flags days in the trailing cost series that ran well
// above the typical active day, scoring each by its excess $ (and z-score).
func rankedAnomalyTargets(s snapshot.Snapshot) []JumpTarget {
	// Use only days with real spend so a run of zero-usage days doesn't drag the
	// mean down and turn every ordinary day into a "spike".
	costs := make([]float64, 0, len(s.DailySeries))
	for _, p := range s.DailySeries {
		if p.CostUSD > 0 {
			costs = append(costs, p.CostUSD)
		}
	}
	if len(costs) < minAnomalyDays {
		return nil
	}

	mean, std := meanStd(costs)
	if std == 0 {
		return nil // perfectly flat spend — nothing anomalous
	}

	out := make([]JumpTarget, 0, 4)
	for _, p := range s.DailySeries {
		if p.CostUSD <= 0 {
			continue
		}
		z := (p.CostUSD - mean) / std
		if z < anomalyZThreshold {
			continue
		}
		excess := p.CostUSD - mean
		out = append(out, JumpTarget{
			Kind:      JumpAnomaly,
			ImpactUSD: excess,
			Weight:    z,
			Label:     "spike " + p.Date,
			Detail:    fmtUSD(p.CostUSD) + " that day · ~" + fmtUSD(excess) + " over typical",
			RecIndex:  -1,
			Date:      p.Date,
		})
	}
	return out
}

// meanStd returns the arithmetic mean and population standard deviation of vs.
// vs is assumed non-empty (callers guard on length).
func meanStd(vs []float64) (mean, std float64) {
	var sum float64
	for _, v := range vs {
		sum += v
	}
	mean = sum / float64(len(vs))
	var sq float64
	for _, v := range vs {
		d := v - mean
		sq += d * d
	}
	std = math.Sqrt(sq / float64(len(vs)))
	return mean, std
}

// NextJumpCursor advances a jump cursor over a list of n targets, wrapping at
// both ends: forward=true is the n key (next target), forward=false is N
// (previous). It returns 0 for an empty list so callers can hold a stable
// cursor. A cur outside [0,n) is normalized before stepping, so an out-of-date
// cursor (e.g. after the list shrank on a watch-mode refresh) still lands in
// range.
func NextJumpCursor(cur, n int, forward bool) int {
	if n <= 0 {
		return 0
	}
	cur = ((cur % n) + n) % n // normalize into range, tolerating negatives
	if forward {
		return (cur + 1) % n
	}
	return (cur - 1 + n) % n
}

// jumpNavTitleStyle / jumpNavCountStyle style the jump-nav status line header.
var (
	jumpNavTitleStyle = accentStyle
	jumpNavCountStyle = dimStyle
)

// RenderJumpNav draws a compact one-line indicator of the current jump target
// for the bottom cluster / status area: a "jump i/n ▸ LABEL — DETAIL" line
// pointing at the target the cursor is on. It returns "" when there are no
// targets (nothing to draw) so the caller can omit the line entirely. width ≤ 0
// means "no constraint"; a positive width truncates the plain text to fit.
func RenderJumpNav(targets []JumpTarget, cursor, width int) string {
	if len(targets) == 0 {
		return ""
	}
	if cursor < 0 || cursor >= len(targets) {
		cursor = ((cursor % len(targets)) + len(targets)) % len(targets)
	}
	t := targets[cursor]

	marker := okStyle.Render("$")
	if t.Kind == JumpAnomaly {
		marker = warnStyle.Render("!")
	}
	head := jumpNavTitleStyle.Render("jump ") +
		jumpNavCountStyle.Render(fmt.Sprintf("%d/%d", cursor+1, len(targets))) +
		" " + marker + " "
	body := valueStyle.Render(t.Label)
	if t.Detail != "" {
		body += dimStyle.Render(" — " + t.Detail)
	}

	line := head + body
	if width > 0 {
		line = truncateJumpNav(line, width)
	}
	return line
}

// RenderJumpList draws the full ranked target list as a multi-line block for a
// help/overlay surface: each target on its own row, the cursor row marked. It
// returns "" for an empty list. This is an optional richer view; RenderJumpNav
// is the compact status-line form.
func RenderJumpList(targets []JumpTarget, cursor int) string {
	if len(targets) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString(jumpNavTitleStyle.Render("Jump targets"))
	b.WriteString(jumpNavCountStyle.Render(fmt.Sprintf("  (%d)", len(targets))))
	b.WriteByte('\n')
	for i, t := range targets {
		cur := "  "
		if i == cursor {
			cur = accentStyle.Render("▸ ")
		}
		marker := okStyle.Render("$")
		if t.Kind == JumpAnomaly {
			marker = warnStyle.Render("!")
		}
		row := fmt.Sprintf("%s%s %s", cur, marker, valueStyle.Render(t.Label))
		if t.Detail != "" {
			row += dimStyle.Render("  " + t.Detail)
		}
		b.WriteString(row)
		if i < len(targets)-1 {
			b.WriteByte('\n')
		}
	}
	return b.String()
}

// truncateJumpNav clamps a styled line to width visible columns, appending an
// ellipsis. It measures on the ANSI-stripped text so color codes don't count
// toward the width; when the line already fits it is returned unchanged.
func truncateJumpNav(line string, width int) string {
	plain := ansi.Strip(line)
	if len([]rune(plain)) <= width {
		return line
	}
	// The styling here is per-segment (not per-glyph), so once we overflow we fall
	// back to a plain, safely-truncated string rather than risk cutting mid-escape.
	runes := []rune(plain)
	if width <= 1 {
		return string(runes[:width])
	}
	return dimStyle.Render(string(runes[:width-1]) + "…")
}
