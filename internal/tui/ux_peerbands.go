package tui

// UX backlog #11 — Peer Percentile Benchmark Bands.
//
// This file scores each rubric ratio the core already emits (the 0–100
// per-factor scores in snapshot.Rating.Components) against a set of *reference
// distributions* — "peer bands" — and renders a percentile line per factor:
//
//	"Cache hit rate — your 40/100 ≈ 30th pct (bottom quartile) · top-decile ≥ 78"
//
// The reference bands are the whole point: with zero telemetry we contextualize a
// raw score against a plausible peer distribution so a bare number becomes
// meaningful. The default bands are DEFINED IN THIS FILE (see defaultPeerBands),
// deliberately NOT read from economics.json, so this feature is self-contained
// and the integrator can swap the map wholesale to A/B alternate reference sets.
//
// Everything here is read-only: it computes no economics, only a position of the
// core's score within a fixed distribution.

import (
	"fmt"
	"sort"
	"strings"

	"tokenomics/internal/core/snapshot"
)

// PeerCheckpoint is one point of a reference distribution: at rubric Score you
// are at roughly Percentile among peers. Checkpoints within a PeerBand are kept
// ascending by Score (and, correspondingly, by Percentile).
type PeerCheckpoint struct {
	Percentile int     // 0–100, e.g. 10, 25, 50, 75, 90
	Score      float64 // the rubric score (0–100) that lands at that percentile
}

// PeerBand is the reference distribution for a single rubric factor. Points must
// be non-empty; EstimatePercentile sorts defensively so callers may pass them in
// any order. Label is display copy; when empty the caller falls back to the
// rubric factor's own label (factorInfoFor).
type PeerBand struct {
	Label  string
	Points []PeerCheckpoint
}

// PeerBands maps a rubric component name (snapshot.RatingComponent.Name, e.g.
// "cache_hit") to its reference distribution. A factor with no entry is skipped
// by the renderer rather than guessed at.
type PeerBands map[string]PeerBand

// DefaultPeerBands returns the built-in reference distributions used when the
// integrator does not supply its own. These are hand-tuned, telemetry-free
// reference curves — a plausible spread of how well-optimized peers score on each
// rubric factor — NOT measured population data, and NOT sourced from
// economics.json. Swap the whole map to compare alternate reference sets.
//
// The keys match economics' rating component names; any factor the core emits
// without a matching key simply renders without a peer line.
func DefaultPeerBands() PeerBands {
	return PeerBands{
		// Cache hit rate: most users cache poorly; the top decile is disciplined.
		"cache_hit": {Label: "Cache hit rate", Points: []PeerCheckpoint{
			{10, 15}, {25, 30}, {50, 48}, {75, 66}, {90, 78}, {99, 90},
		}},
		// Model right-sizing: a wide spread — many over-reach for the top model.
		"model_right_size": {Label: "Model right-sizing", Points: []PeerCheckpoint{
			{10, 20}, {25, 38}, {50, 55}, {75, 72}, {90, 85}, {99, 95},
		}},
		// Context compaction: skewed low until auto-compaction is adopted.
		"context_hygiene": {Label: "Context compaction", Points: []PeerCheckpoint{
			{10, 12}, {25, 28}, {50, 45}, {75, 63}, {90, 80}, {99, 92},
		}},
		// Batch API usage: bimodal in practice; most interactive users score low.
		"batch": {Label: "Batch API usage", Points: []PeerCheckpoint{
			{10, 5}, {25, 15}, {50, 35}, {75, 60}, {90, 82}, {99, 96},
		}},
		// Plan utilization: many under-use subsidized headroom; a few max it out.
		"plan_utilization": {Label: "Plan utilization", Points: []PeerCheckpoint{
			{10, 25}, {25, 42}, {50, 58}, {75, 74}, {90, 87}, {99, 97},
		}},
	}
}

// sortedPoints returns the band's checkpoints ascending by Score, defensively
// copying so the caller's slice is never mutated. An empty band yields nil.
func (b PeerBand) sortedPoints() []PeerCheckpoint {
	if len(b.Points) == 0 {
		return nil
	}
	pts := make([]PeerCheckpoint, len(b.Points))
	copy(pts, b.Points)
	sort.Slice(pts, func(i, j int) bool { return pts[i].Score < pts[j].Score })
	return pts
}

// EstimatePercentile maps a rubric score (0–100) to an estimated peer percentile
// (0–100) by piecewise-linear interpolation across the band's checkpoints.
// Scores below the lowest checkpoint clamp toward 0; scores above the highest
// clamp toward 100. A band with no points returns 0.
func EstimatePercentile(b PeerBand, score float64) int {
	pts := b.sortedPoints()
	if len(pts) == 0 {
		return 0
	}
	// Below the first checkpoint: interpolate from (score 0, pct 0).
	if score <= pts[0].Score {
		lo := PeerCheckpoint{Percentile: 0, Score: 0}
		return interpPct(lo, pts[0], score)
	}
	// Above the last checkpoint: interpolate toward (score 100, pct 100).
	last := pts[len(pts)-1]
	if score >= last.Score {
		hi := PeerCheckpoint{Percentile: 100, Score: 100}
		if last.Score >= 100 {
			return clampPct(last.Percentile)
		}
		return interpPct(last, hi, score)
	}
	// Between two checkpoints.
	for i := 0; i+1 < len(pts); i++ {
		if score >= pts[i].Score && score <= pts[i+1].Score {
			return interpPct(pts[i], pts[i+1], score)
		}
	}
	return clampPct(last.Percentile)
}

// interpPct linearly interpolates the percentile at score between the two
// checkpoints lo and hi (lo.Score <= score <= hi.Score).
func interpPct(lo, hi PeerCheckpoint, score float64) int {
	span := hi.Score - lo.Score
	if span <= 0 {
		return clampPct(hi.Percentile)
	}
	frac := (score - lo.Score) / span
	p := float64(lo.Percentile) + frac*float64(hi.Percentile-lo.Percentile)
	return clampPct(int(p + 0.5))
}

func clampPct(p int) int {
	if p < 0 {
		return 0
	}
	if p > 100 {
		return 100
	}
	return p
}

// topDecileScore returns the rubric score at (or nearest above) the 90th
// percentile of the band — the "top-decile is N" target the copy references. ok
// is false for an empty band.
func topDecileScore(b PeerBand) (float64, bool) {
	pts := b.sortedPoints()
	if len(pts) == 0 {
		return 0, false
	}
	for _, p := range pts {
		if p.Percentile >= 90 {
			return p.Score, true
		}
	}
	return pts[len(pts)-1].Score, true
}

// percentileTier returns a short human tier phrase for an estimated percentile,
// e.g. "bottom quartile", "above median", "top decile".
func percentileTier(pct int) string {
	switch {
	case pct >= 90:
		return "top decile"
	case pct >= 75:
		return "top quartile"
	case pct >= 50:
		return "above median"
	case pct >= 25:
		return "below median"
	default:
		return "bottom quartile"
	}
}

// percentileStyle color-codes an estimated percentile: green when comfortably
// above peers, amber mid-pack, dim/warn at the bottom.
func percentileStyle(pct int) (styled func(...string) string) {
	switch {
	case pct >= 75:
		return okStyle.Render
	case pct >= 40:
		return warnStyle.Render
	default:
		return dimStyle.Render
	}
}

// ordinal renders an integer as an English ordinal ("1st", "22nd", "30th").
func ordinal(n int) string {
	suffix := "th"
	if n%100 < 11 || n%100 > 13 {
		switch n % 10 {
		case 1:
			suffix = "st"
		case 2:
			suffix = "nd"
		case 3:
			suffix = "rd"
		}
	}
	return fmt.Sprintf("%d%s", n, suffix)
}

// peerPositionBar renders a fixed-width meter of where the user's score sits
// (0→100 left→right) with a caret at the top-decile target, so the position is
// legible without color.
func peerPositionBar(score, topDecile float64, width int) string {
	if width < 4 {
		width = 4
	}
	fill := int(score/100*float64(width) + 0.5)
	if fill < 0 {
		fill = 0
	}
	if fill > width {
		fill = width
	}
	mark := int(topDecile/100*float64(width) + 0.5)
	if mark < 0 {
		mark = 0
	}
	if mark >= width {
		mark = width - 1
	}
	cells := make([]rune, width)
	for i := 0; i < width; i++ {
		if i < fill {
			cells[i] = '█'
		} else {
			cells[i] = '░'
		}
	}
	filledPart := okStyle.Render(string(cells[:fill]))
	emptyPart := dimStyle.Render(string(cells[fill:]))
	// Annotate the top-decile target: accent when the user has reached/passed it,
	// dim when it is still ahead of them.
	var target string
	if mark < fill {
		target = "  " + accentStyle.Render(fmt.Sprintf("(top-decile ≥ %.0f)", topDecile))
	} else {
		target = "  " + dimStyle.Render(fmt.Sprintf("(top-decile ≥ %.0f)", topDecile))
	}
	return filledPart + emptyPart + target
}

// PeerBandLine formats a single factor's percentile line. name is the rubric
// component name (for label fallback), score is its 0–100 rubric score, and band
// is its reference distribution. The returned string is a single line with no
// trailing newline.
func PeerBandLine(name string, score float64, band PeerBand) string {
	label := band.Label
	if strings.TrimSpace(label) == "" {
		label = factorInfoFor(name).label
	}
	pct := EstimatePercentile(band, score)
	tier := percentileTier(pct)
	style := percentileStyle(pct)

	head := valueStyle.Render(fmt.Sprintf("%-20s", label))
	pos := style(fmt.Sprintf("your %.0f/100 ≈ %s pct (%s)", score, ordinal(pct), tier))

	line := head + " " + pos
	if td, ok := topDecileScore(band); ok {
		bar := peerPositionBar(score, td, 16)
		line += "\n" + strings.Repeat(" ", 21) + bar
	}
	return line
}

// PeerBandsView renders the full "Peer Percentile Benchmark Bands" panel for a
// snapshot: one percentile line per rubric factor that has a matching reference
// band, plus a header and a footnote clarifying the bands are reference curves,
// not live peer telemetry.
//
// Pass DefaultPeerBands() for the built-in reference set, or a custom map to
// override. Factors without a band entry are silently skipped; if no factor
// matches (or there is no usage yet) an explanatory placeholder is shown.
func PeerBandsView(snap snapshot.Snapshot, bands PeerBands) string {
	var b strings.Builder
	b.WriteString(panelTitleStyle.Render("Peer percentile bands — how your ratios stack up") + "\n")

	comps := snap.Rating.Components
	rendered := 0
	if len(comps) == 0 || snap.Rating.Grade == "" || snap.Rating.Grade == "N/A" {
		b.WriteString(dimStyle.Render("no usage yet — run some sessions to place your ratios against the bands"))
		return panelBoxStyle.Render(b.String())
	}

	for _, c := range comps {
		band, ok := bands[c.Name]
		if !ok || len(band.Points) == 0 {
			continue
		}
		b.WriteString(PeerBandLine(c.Name, c.Score, band) + "\n")
		rendered++
	}

	if rendered == 0 {
		b.WriteString(dimStyle.Render("(no reference bands configured for the current rubric factors)"))
		return panelBoxStyle.Render(b.String())
	}

	b.WriteString("\n" + dimStyle.Render("percentiles are vs built-in reference bands (no telemetry) — a plausible peer spread, not measured data"))
	return panelBoxStyle.Render(b.String())
}

// PeerBandsView is the Model-bound convenience the integrator can call from a
// dedicated view branch: it uses the model's own snapshot and the default bands.
func (m Model) PeerBandsView() string {
	return PeerBandsView(m.snap, DefaultPeerBands())
}
