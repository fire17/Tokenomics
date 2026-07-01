package tui

import (
	"math"
	"strings"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/snapshot"
)

// ux_kpi.go carries the low-level, snapshot-agnostic primitives behind the two
// KPI upgrades that kpi.go wires to the snapshot:
//
//   - #6 Goal-Tracking KPI Bullet Graphs: renderBullet draws a compact,
//     single-row bullet graph — a faint good/warn/over band track, a bright
//     actual-value bar, and a target tick — from a pure bulletSpec, so any
//     caller can describe a KPI-vs-goal without touching snapshot types.
//   - #8 Unit-Economics Normalizer: computeUnitEcon derives the normalized
//     efficiency ratios ($/1M-tokens, $/session, $/active-day) from a snapshot
//     (+ an externally-known session count), keeping the math testable and
//     apart from formatting.
//
// Both are deliberately generic (VAL-ARCH / "swappable candidates"): the render
// primitive knows nothing about which KPIs exist, and the econ computation knows
// nothing about how the numbers are laid out.

// Bullet-graph styles. colHot / colOK / colWarn come from style.go; the strip
// never needs new palette entries. The band tints reuse the light '░' glyph so
// the good/warn/over regions read as a faint background, the '█' value bar is
// bold so it pops as the measured value, and the tick is near-white so it stays
// visible over both filled and empty track cells (and remains a distinct glyph
// on a no-color terminal, so the bullet degrades to plain ASCII shapes).
var (
	kpiOverStyle  = lipgloss.NewStyle().Foreground(colHot)
	kpiTickStyle  = valueStyle.Bold(true)
	kpiTrackChar  = '░'
	kpiValueChar  = '█'
	kpiTargetChar = '┃'
)

// bulletTrackW is the fixed inner width (in cells) of every bullet track, so all
// KPI rows align into one column regardless of value.
const bulletTrackW = 22

// bulletSpec fully describes one bullet graph independent of the snapshot: the
// actual value, the target tick, the scale max (end of the track), and the two
// band edges as fractions of max (ascending). higherBetter flips which end is
// "good": for a lower-is-better metric (cost, waste) the left/low band is green
// and the right/high band is red; for a higher-is-better metric (rating, ×,
// cache-hit) the mapping reverses. fmt renders both the value and target text.
type bulletSpec struct {
	value        float64
	target       float64
	max          float64
	edge1, edge2 float64 // band boundaries as fractions of max, 0 < edge1 < edge2 < 1
	higherBetter bool
	fmt          func(float64) string
}

// bandOf classifies a fraction (0..1 of max) into band 0/1/2 by the edges.
func (b bulletSpec) bandOf(frac float64) int {
	switch {
	case frac < b.edge1:
		return 0
	case frac < b.edge2:
		return 1
	default:
		return 2
	}
}

// bandStyle maps a band index to its color, honoring the metric's direction.
func (b bulletSpec) bandStyle(band int) lipgloss.Style {
	// Ascending position → status. Lower-is-better: low band is good (green).
	order := []lipgloss.Style{okStyle, warnStyle, kpiOverStyle}
	if b.higherBetter {
		order = []lipgloss.Style{kpiOverStyle, warnStyle, okStyle}
	}
	if band < 0 {
		band = 0
	}
	if band > 2 {
		band = 2
	}
	return order[band]
}

// cellsFor maps a value to a whole number of track cells, clamped to the track.
func cellsFor(v, max float64) int {
	if max <= 0 {
		return 0
	}
	c := int(math.Round(v / max * float64(bulletTrackW)))
	if c < 0 {
		c = 0
	}
	if c > bulletTrackW {
		c = bulletTrackW
	}
	return c
}

// renderBullet draws one bullet track and returns both its plain form (for
// width measurement/truncation) and its styled form. The track is bulletTrackW
// cells wide: empty cells show a faint band tint, cells up to the value show a
// bold bar colored by the VALUE's own status (so the bar's color is the headline
// verdict), and the target cell is overwritten with a bright tick.
func renderBullet(b bulletSpec) (plain, styled string) {
	if b.max <= 0 {
		b.max = 1
	}
	valueCells := cellsFor(b.value, b.max)
	valueStatus := b.bandStyle(b.bandOf(b.value / b.max))

	// Target index within [0, bulletTrackW-1] so the tick always sits on the track.
	targetIdx := cellsFor(b.target, b.max)
	if targetIdx >= bulletTrackW {
		targetIdx = bulletTrackW - 1
	}

	var sb strings.Builder
	var pb strings.Builder
	for i := 0; i < bulletTrackW; i++ {
		switch {
		case i == targetIdx:
			pb.WriteRune(kpiTargetChar)
			sb.WriteString(kpiTickStyle.Render(string(kpiTargetChar)))
		case i < valueCells:
			pb.WriteRune(kpiValueChar)
			sb.WriteString(valueStatus.Bold(true).Render(string(kpiValueChar)))
		default:
			frac := (float64(i) + 0.5) / float64(bulletTrackW)
			st := b.bandStyle(b.bandOf(frac))
			pb.WriteRune(kpiTrackChar)
			sb.WriteString(st.Render(string(kpiTrackChar)))
		}
	}
	return pb.String(), sb.String()
}

// unitEcon holds the normalized efficiency ratios for #8. Each has a companion
// "ok" flag so the caller omits a ratio it cannot honestly compute (no tokens,
// unknown session count, no active-day history) rather than showing a fabricated
// or divide-by-zero number.
type unitEcon struct {
	perMTokUSD      float64
	perSessionUSD   float64
	perActiveDayUSD float64
	activeDays      int
	hasPerMTok      bool
	hasPerSession   bool
	hasPerActiveDay bool
}

// computeUnitEcon derives the normalized ratios from a snapshot plus an
// externally-known session count (the same count the freshness stamp is fed;
// pass 0/negative when unknown to omit $/session).
//
//   - $/1M-tokens uses all-time totals (total cost ÷ total tokens × 1e6).
//   - $/session uses all-time total cost ÷ sessions.
//   - $/active-day uses the trailing daily series: its summed cost ÷ the number
//     of days in it that actually had spend, so idle days don't dilute the rate.
func computeUnitEcon(s snapshot.Snapshot, sessions int) unitEcon {
	var ue unitEcon
	totalCost := s.Windows.Total.CostUSD
	totalTok := s.Windows.Total.Tokens.TotalTokens

	if totalTok > 0 {
		ue.perMTokUSD = totalCost / float64(totalTok) * 1e6
		ue.hasPerMTok = true
	}
	if sessions > 0 {
		ue.perSessionUSD = totalCost / float64(sessions)
		ue.hasPerSession = true
	}

	var seriesCost float64
	for _, d := range s.DailySeries {
		if d.CostUSD > 0 {
			ue.activeDays++
			seriesCost += d.CostUSD
		}
	}
	if ue.activeDays > 0 {
		ue.perActiveDayUSD = seriesCost / float64(ue.activeDays)
		ue.hasPerActiveDay = true
	}
	return ue
}
