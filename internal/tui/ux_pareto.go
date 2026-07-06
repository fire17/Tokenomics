package tui

import (
	"fmt"
	"math"
	"sort"
	"strings"

	"tokenomics/internal/core/snapshot"
)

// ux_pareto.go implements UX backlog item #15 — the Avoidable-Spend Pareto.
//
// It decomposes the measured total spend into a small, ranked set of avoidable-
// spend "waste buckets" — the recoverable dollars the core already attributes to
// each optimization lever — and headlines the single top offender:
//
//	"$48 of $77 (62%) is recoverable — mostly context bloat."
//
// This turns the raw savings numbers into a root-caused, ranked diagnosis of
// exactly where dollars leak. It is a PURE presentation of the snapshot: it
// computes no economics of its own (VAL-ARCH: the frontend prices nothing). Each
// bucket's dollar figure is the core's own recoverable-savings figure for that
// lever (Savings.CacheUSD / ModelSwapUSD / CompactionUSD); this file only sums,
// ranks, shares, and renders them, and it honors the core's measured-vs-estimate
// tagging (Savings.Estimates) so an estimated bucket is never shown as hard fact.

// WasteBucket is one avoidable-spend category: a recoverable dollar figure the
// core attributes to a single optimization lever, plus its display label, the
// short root-cause phrase used in the headline, and whether the figure is a
// core-flagged estimate rather than a measured/realized number.
type WasteBucket struct {
	// Key is the snapshot Savings.Estimates key for this bucket (e.g. "cache_usd"),
	// so a caller can cross-reference the measured/estimate tagging.
	Key string
	// Label is the human-readable bucket name shown in the panel rows.
	Label string
	// Cause is the short root-cause phrase used in the headline ("mostly <cause>").
	Cause string
	// USD is the recoverable spend the core attributes to this lever.
	USD float64
	// Estimate is true when the core flagged this figure as a configurable estimate
	// (Savings.Estimates contains Key) rather than a measured/realized saving.
	Estimate bool
}

// ParetoBreakdown is the decomposition of measured total spend into ranked
// avoidable-spend buckets. It is a pure function of the snapshot (see
// ComputeParetoBreakdown) and carries everything the renderers need.
type ParetoBreakdown struct {
	// TotalUSD is the measured total spend the recoverable buckets are compared
	// against (Windows.Total.CostUSD).
	TotalUSD float64
	// RecoverableUSD is the sum of the bucket dollar figures — the headline "of
	// $Total, $Recoverable is avoidable" number.
	RecoverableUSD float64
	// RecoverablePct is RecoverableUSD / TotalUSD as a 0..1 fraction (0 when there
	// is no total spend).
	RecoverablePct float64
	// Buckets are the non-empty waste buckets sorted descending by USD (top offender
	// first). Empty when nothing is recoverable.
	Buckets []WasteBucket
	// Top is the largest bucket (Buckets[0]); its zero value when Buckets is empty.
	Top WasteBucket
	// AnyEstimate is true when at least one included bucket is a core-flagged
	// estimate, so a caller can add a single "(some figures are estimates)" caveat.
	AnyEstimate bool
}

// HasData reports whether there is anything meaningful to render: measured spend
// exists and at least one recoverable bucket was found.
func (p ParetoBreakdown) HasData() bool {
	return p.TotalUSD > 0 && len(p.Buckets) > 0
}

// ComputeParetoBreakdown decomposes the snapshot's measured total spend into the
// avoidable-spend waste buckets, ranked descending with the top offender
// identified. It reads only existing snapshot figures — the per-lever recoverable
// dollars the core already computed — so it invents no economics. Buckets with a
// non-positive dollar figure are dropped, so an all-zero snapshot yields an empty
// (but valid) breakdown.
func ComputeParetoBreakdown(s snapshot.Snapshot) ParetoBreakdown {
	est := estimateKeys(s)
	candidates := []WasteBucket{
		// Order here is only the tie-break seed; the real order is the descending sort
		// below. The three buckets mirror the three levers the core prices.
		{Key: "cache_usd", Label: "uncached re-reads", Cause: "uncached re-reads", USD: s.Savings.CacheUSD},
		{Key: "model_swap_usd", Label: "oversized-model tokens", Cause: "oversized-model tokens", USD: s.Savings.ModelSwapUSD},
		{Key: "compaction_usd", Label: "context re-processing", Cause: "context bloat", USD: s.Savings.CompactionUSD},
	}

	p := ParetoBreakdown{TotalUSD: s.Windows.Total.CostUSD}
	for _, b := range candidates {
		if b.USD <= 0 {
			continue
		}
		if est[b.Key] {
			b.Estimate = true
			p.AnyEstimate = true
		}
		p.RecoverableUSD += b.USD
		p.Buckets = append(p.Buckets, b)
	}

	// Descending by dollars; stable-friendly tie-break on label keeps output
	// deterministic when two buckets are equal.
	sort.SliceStable(p.Buckets, func(i, j int) bool {
		if p.Buckets[i].USD != p.Buckets[j].USD {
			return p.Buckets[i].USD > p.Buckets[j].USD
		}
		return p.Buckets[i].Label < p.Buckets[j].Label
	})
	if len(p.Buckets) > 0 {
		p.Top = p.Buckets[0]
	}
	if p.TotalUSD > 0 {
		p.RecoverablePct = p.RecoverableUSD / p.TotalUSD
	}
	return p
}

// estimateKeys turns Savings.Estimates into a set for O(1) lookup.
func estimateKeys(s snapshot.Snapshot) map[string]bool {
	m := make(map[string]bool, len(s.Savings.Estimates))
	for _, k := range s.Savings.Estimates {
		m[k] = true
	}
	return m
}

// ParetoHeadline renders the single-line verdict, e.g.
//
//	"$48 of $77 (62%) recoverable — mostly context bloat"
//
// The recoverable dollars are accented, the top offender is named, and an
// "(est)" flag is appended when the top bucket is a core-flagged estimate. It
// returns "" when there is no measured spend or nothing recoverable, so a caller
// can conditionally place it without a guard.
func ParetoHeadline(s snapshot.Snapshot) string {
	return paretoHeadlineFrom(ComputeParetoBreakdown(s))
}

func paretoHeadlineFrom(p ParetoBreakdown) string {
	if !p.HasData() {
		return ""
	}
	pct := int(math.Round(p.RecoverablePct * 100))
	head := accentStyle.Render(fmtUSD(p.RecoverableUSD)) +
		dimStyle.Render(" of "+fmtUSD(p.TotalUSD)+" ("+fmt.Sprintf("%d%%", pct)+") recoverable")
	tag := ""
	if p.Top.Estimate {
		tag = " " + warnStyle.Render("(est)")
	}
	return head + dimStyle.Render(" — mostly ") + warnStyle.Render(p.Top.Cause) + tag
}

// ParetoView renders the full bordered Avoidable-Spend Pareto panel: the headline
// verdict, then one ranked row per waste bucket — a heat-colored proportional
// bar, the bucket label, its dollars, its share of the recoverable total, and a
// measured/estimate tag. It returns "" when there is nothing to show (no measured
// spend or nothing recoverable) so it can be dropped into a layout unconditionally.
func ParetoView(s snapshot.Snapshot) string {
	return ParetoViewWidth(s, 0)
}

// ParetoViewWidth is ParetoView with an explicit target width for the bars. width
// <= 0 (the static/piped surface) uses a sensible default bar width. The panel
// itself sizes to its content; width only tunes the inline bar length.
func ParetoViewWidth(s snapshot.Snapshot, width int) string {
	p := ComputeParetoBreakdown(s)
	if !p.HasData() {
		return ""
	}

	// Bar width: derive from the requested width but clamp to a legible range so a
	// very wide or very narrow terminal still reads well. Shares are taken against
	// the LARGEST bucket so the top offender fills the bar and the rest read relative
	// to it (a classic Pareto emphasis).
	barW := 24
	if width > 40 {
		barW = width / 3
	}
	if barW < 10 {
		barW = 10
	}
	if barW > 40 {
		barW = 40
	}
	maxUSD := p.Top.USD

	// Column widths for aligned labels/dollars.
	labelW := 0
	for _, b := range p.Buckets {
		if n := len(b.Label); n > labelW {
			labelW = n
		}
	}

	var body strings.Builder
	body.WriteString(paretoHeadlineFrom(p) + "\n\n")

	for _, b := range p.Buckets {
		relShare := 0.0
		if maxUSD > 0 {
			relShare = b.USD / maxUSD
		}
		recShare := 0.0
		if p.RecoverableUSD > 0 {
			recShare = b.USD / p.RecoverableUSD
		}
		bar := heatStyle(recShare).Render(paretoBar(relShare, barW))
		tag := okStyle.Render("(measured)")
		if b.Estimate {
			tag = warnStyle.Render("(est)")
		}
		fmt.Fprintf(
			&body, "%s %s  %s %s  %s\n",
			valueStyle.Render(fmt.Sprintf("%-*s", labelW, b.Label)),
			bar,
			accentStyle.Render(fmtUSD(b.USD)),
			dimStyle.Render(fmt.Sprintf("(%d%%)", int(math.Round(recShare*100)))),
			tag,
		)
	}

	if p.AnyEstimate {
		body.WriteString("\n" + dimStyle.Render("(est) = configurable estimate, not a measured saving"))
	}

	return panel("Avoidable-spend Pareto", strings.TrimRight(body.String(), "\n"))
}

// paretoBar builds a fixed-width proportional bar (filled █ up to share, ░ for
// the remainder). share is clamped to 0..1 and width to ≥1, so it never panics or
// overflows. The caller colors it (heatStyle); on a no-color terminal the block
// glyphs still convey the proportion.
func paretoBar(share float64, width int) string {
	if width < 1 {
		width = 1
	}
	if share < 0 {
		share = 0
	}
	if share > 1 {
		share = 1
	}
	filled := int(math.Round(share * float64(width)))
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	return strings.Repeat("█", filled) + strings.Repeat("░", width-filled)
}
