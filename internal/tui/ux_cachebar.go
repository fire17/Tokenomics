package tui

// UX backlog #17 — Cache-Composition Stacked Bar.
//
// A 100%-width horizontal stacked bar for a single usage window, splitting the
// period's tokens into four segments — input / output / cache-write / cache-read
// — and SPOTLIGHTING the cache-read segment (the ~10%-of-input-price tokens that
// are the single biggest lever in Claude-Code-style usage). A large cache-read
// slice means strong cache leverage; a cache-write slice that dwarfs cache-read
// means you are paying to WRITE a cache you never reuse — a legible leak.
//
// This file owns ONLY the feature's logic + render. It exposes a small, stable
// API the integrator wires into the panel layout (see the integration note in
// the task result). It edits no other file.

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/snapshot"
)

// CacheBarPeriod selects which usage window the cache-composition bar summarizes.
// It maps 1:1 onto snapshot.UsageWindows so the integrator can bind it to the
// same window selector the Usage panel already uses.
type CacheBarPeriod int

const (
	// CacheBarDay picks the 1D (rolling day) rollup.
	CacheBarDay CacheBarPeriod = iota
	// CacheBarWeek picks the 1W (rolling week) rollup.
	CacheBarWeek
	// CacheBarMonth picks the 1M (rolling month) rollup.
	CacheBarMonth
	// CacheBarTotal picks the all-time rollup.
	CacheBarTotal
)

// cacheBarLabel is the short human label for a period, shown in the panel title.
func (p CacheBarPeriod) label() string {
	switch p {
	case CacheBarDay:
		return "1D"
	case CacheBarWeek:
		return "1W"
	case CacheBarMonth:
		return "1M"
	default:
		return "total"
	}
}

// tokensFor returns the TokenTotals for this period from a snapshot.
func (p CacheBarPeriod) tokensFor(s snapshot.Snapshot) snapshot.TokenTotals {
	switch p {
	case CacheBarDay:
		return s.Windows.Day.Tokens
	case CacheBarWeek:
		return s.Windows.Week.Tokens
	case CacheBarMonth:
		return s.Windows.Month.Tokens
	default:
		return s.Windows.Total.Tokens
	}
}

// cacheBarSeg describes one stacked segment: its label, raw token count, and the
// styles used for its bar glyphs and its legend text. spotlight marks the single
// segment (cache-read) the widget is built to draw the eye to.
type cacheBarSeg struct {
	label     string
	tokens    int64
	barStyle  lipgloss.Style
	textStyle lipgloss.Style
	spotlight bool
}

// Segment styles. cache-read is the spotlight: bold accent (teal). cache-write
// is amber (the potential "write-and-never-reuse" leak). input/output are the
// neutral bulk. These reuse the package palette so the widget matches the rest
// of the dashboard.
var (
	cacheBarInputStyle = lipgloss.NewStyle().Foreground(colDim)
	cacheBarOutStyle   = lipgloss.NewStyle().Foreground(colHeader)
	cacheBarWriteStyle = lipgloss.NewStyle().Foreground(colWarn)
	cacheBarReadStyle  = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
)

// cacheBarSegs builds the four ordered segments for a TokenTotals. Order is
// input → output → cache-write → cache-read so the spotlighted cache-read slice
// always sits at the trailing (right) edge of the bar.
func cacheBarSegs(tt snapshot.TokenTotals) []cacheBarSeg {
	return []cacheBarSeg{
		{label: "input", tokens: tt.InputTokens, barStyle: cacheBarInputStyle, textStyle: dimStyle},
		{label: "output", tokens: tt.OutputTokens, barStyle: cacheBarOutStyle, textStyle: valueStyle},
		{label: "cache-write", tokens: tt.CacheCreationTokens, barStyle: cacheBarWriteStyle, textStyle: warnStyle},
		{label: "cache-read", tokens: tt.CacheReadTokens, barStyle: cacheBarReadStyle, textStyle: accentStyle, spotlight: true},
	}
}

// cacheBarDenom sums the four composition segments. The bar is normalized to
// this sum (a true 100%-width split of the four token types) rather than
// TokenTotals.TotalTokens, which may include token types outside these four.
func cacheBarDenom(tt snapshot.TokenTotals) int64 {
	return tt.InputTokens + tt.OutputTokens + tt.CacheCreationTokens + tt.CacheReadTokens
}

// allocWidths distributes width cells across the segments proportionally to each
// segment's token count, using largest-remainder rounding so the parts sum to
// EXACTLY width (a real 100%-width bar with no rounding drift). Any non-zero
// segment gets at least 1 cell when width permits, so a tiny-but-real slice
// (e.g. a sliver of cache-read) never silently disappears.
// rem is a per-segment fractional remainder used by allocWidths' largest-remainder
// rounding.
type rem struct {
	idx  int
	frac float64
}

func allocWidths(segs []cacheBarSeg, denom int64, width int) []int {
	widths := make([]int, len(segs))
	if width <= 0 || denom <= 0 {
		return widths
	}

	var rems []rem
	used := 0
	for i, seg := range segs {
		if seg.tokens <= 0 {
			continue
		}
		exact := float64(seg.tokens) / float64(denom) * float64(width)
		base := int(exact)
		if base == 0 {
			base = 1 // keep a visible sliver for any non-zero segment
		}
		widths[i] = base
		used += base
		rems = append(rems, rem{idx: i, frac: exact - float64(int(exact))})
	}

	// Reconcile to exactly width: hand out (or reclaim) cells by descending
	// remainder so the bar always fills its track precisely.
	for used < width && len(rems) > 0 {
		best, bi := -1.0, -1
		for j, r := range rems {
			if r.frac > best {
				best, bi = r.frac, j
			}
		}
		widths[rems[bi].idx]++
		used++
		rems[bi].frac = -1 // spend each remainder credit once
		if allRemaindersSpent(rems) {
			// reset so we can keep topping up if width still exceeds used
			for j := range rems {
				rems[j].frac = 0
			}
		}
	}
	for used > width {
		// Trim from the widest segment that can spare a cell (keep >=1).
		wi := -1
		for i := range widths {
			if widths[i] > 1 && (wi < 0 || widths[i] > widths[wi]) {
				wi = i
			}
		}
		if wi < 0 {
			break
		}
		widths[wi]--
		used--
	}
	return widths
}

// allRemaindersSpent reports whether every remainder credit has been consumed.
func allRemaindersSpent(rems []rem) bool {
	for _, r := range rems {
		if r.frac >= 0 {
			return false
		}
	}
	return true
}

// pct returns the integer-ish percentage share of n within denom (0 when denom
// is 0), formatted to one decimal for small shares so a real sliver isn't shown
// as a flat 0%.
func cacheBarPct(n, denom int64) string {
	if denom <= 0 {
		return "0%"
	}
	p := float64(n) / float64(denom) * 100
	if p > 0 && p < 1 {
		return fmt.Sprintf("%.1f%%", p)
	}
	return fmt.Sprintf("%.0f%%", p)
}

// CacheCompositionBar renders JUST the 100%-width stacked bar glyph line (no
// border, no title, no legend) for a TokenTotals, filling exactly width cells.
// It returns a single styled line. When width <= 0 or there are no tokens it
// returns an empty string. Use this if you want to embed the raw bar inside an
// existing panel; use CacheCompositionPanel for the full boxed widget.
func CacheCompositionBar(tt snapshot.TokenTotals, width int) string {
	denom := cacheBarDenom(tt)
	if width <= 0 || denom <= 0 {
		return ""
	}
	segs := cacheBarSegs(tt)
	widths := allocWidths(segs, denom, width)
	var b strings.Builder
	for i, seg := range segs {
		if widths[i] <= 0 {
			continue
		}
		b.WriteString(seg.barStyle.Render(strings.Repeat("█", widths[i])))
	}
	return b.String()
}

// cacheBarLegend renders the per-segment legend line: "input 40% · output 5% ·
// cache-write 15% · cache-read 40% (1.2M)". Each entry is colored to match its
// bar segment; the spotlighted cache-read entry also carries its raw token count
// so the lever's absolute size is legible.
func cacheBarLegend(segs []cacheBarSeg, denom int64) string {
	var parts []string
	for _, seg := range segs {
		entry := seg.textStyle.Render(seg.label+" ") + seg.textStyle.Render(cacheBarPct(seg.tokens, denom))
		if seg.spotlight {
			entry += dimStyle.Render(" (" + fmtTokens(seg.tokens) + ")")
		}
		parts = append(parts, entry)
	}
	return strings.Join(parts, dimStyle.Render(" · "))
}

// cacheBarSpotlight renders the one-line takeaway under the bar, keyed to the
// cache economics: strong leverage when cache-read dominates, a flagged leak
// when cache-write exceeds cache-read (you pay to write a cache you don't reuse),
// and a neutral prompt when there's little cache activity at all.
func cacheBarSpotlight(tt snapshot.TokenTotals, denom int64) string {
	read := tt.CacheReadTokens
	write := tt.CacheCreationTokens
	readPct := 0.0
	if denom > 0 {
		readPct = float64(read) / float64(denom) * 100
	}
	switch {
	case read == 0 && write == 0:
		return dimStyle.Render("cache-read: no cache activity yet — enabling prompt caching is the biggest lever here.")
	case write > read && write > 0:
		ratio := float64(write) / float64(max64(read, 1))
		return warnStyle.Render(fmt.Sprintf("cache-read leak: cache-write is %.1f× cache-read — you're paying to write a cache you rarely reuse.", ratio))
	case readPct >= 50:
		return okStyle.Render(fmt.Sprintf("cache-read: strong leverage — %.0f%% of tokens served from cache at ~10%% of input price.", readPct))
	default:
		return accentStyle.Render(fmt.Sprintf("cache-read: %s of tokens reused from cache — room to grow this cheap-token share.", cacheBarPct(read, denom)))
	}
}

// max64 returns the larger of two int64s (guards a divide-by-zero in the ratio).
func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

// CacheCompositionBody renders the widget's INNER body (bar + legend + spotlight
// line) without the surrounding panel border, laid out for an inner content
// width of innerWidth cells. Returns "" when there is nothing to show. This is
// the reusable core if the integrator wants to place the content somewhere other
// than a standalone bordered panel.
func CacheCompositionBody(tt snapshot.TokenTotals, innerWidth int) string {
	denom := cacheBarDenom(tt)
	if denom <= 0 {
		return dimStyle.Render("no token activity in this period yet.")
	}
	barW := innerWidth
	if barW < 8 {
		barW = 8 // keep a minimally legible bar even in a narrow layout
	}
	segs := cacheBarSegs(tt)
	bar := CacheCompositionBar(tt, barW)
	legend := cacheBarLegend(segs, denom)
	spot := cacheBarSpotlight(tt, denom)
	return lipgloss.JoinVertical(lipgloss.Left, bar, legend, spot)
}

// CacheCompositionPanel renders the full bordered widget for the ALL-TIME window
// (the safe default when no period selector is wired). width is the target outer
// width; the bar is drawn to fill the inner track. Convenience wrapper over
// CacheCompositionPanelFor.
func CacheCompositionPanel(s snapshot.Snapshot, width int) string {
	return CacheCompositionPanelFor(s, CacheBarTotal, width)
}

// CacheCompositionPanelFor renders the full bordered widget for a chosen period.
// It returns a titled, rounded-border panel (matching the other dashboard
// panels) ready to drop into the panel row/column. width is the target OUTER
// width; the inner bar track is width minus the border+padding (4 cells). Pass
// width <= 0 to fall back to a reasonable default track.
func CacheCompositionPanelFor(s snapshot.Snapshot, period CacheBarPeriod, width int) string {
	inner := width - 4 // rounded border (2) + horizontal padding (2)
	if width <= 0 {
		inner = 56
	}
	if inner < 8 {
		inner = 8
	}
	tt := period.tokensFor(s)
	title := "Cache composition · " + period.label()
	return panel(title, CacheCompositionBody(tt, inner))
}
