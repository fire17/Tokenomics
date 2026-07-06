package tui

import (
	"fmt"
	"math"
	"strings"

	"tokenomics/internal/core/snapshot"
)

// ux_headroom.go implements UX backlog item #18 — "Compaction Headroom Gauge".
//
// It renders a gauge of the TYPICAL context fill vs the model's context window
// and the dollars you re-bill PER TURN at that fill, tied straight to the
// "auto-compaction at ~50%" recommendation (the shipped AutoCompact skill).
// Long contexts re-bill the whole prefix on every turn, so a nearly-full window
// silently multiplies cost; visualizing headroom against the compaction line
// makes that lever tangible and connects the CLI diagnosis to the shipped fix.
//
// The core (ComputeHeadroom) is a PURE function — fill tokens, window size, an
// input price, and a compaction threshold in → a fully-derived gauge out — with
// no dependency on Model, styles, or terminal state, so it is trivially testable
// and reusable by the headless surface. The render helpers layer the existing
// package styles/formatters on top.
//
// Where does the fill/window come from? The snapshot has no per-turn context
// figure, so the integrator supplies the observed/typical fill and the model
// window (e.g. from the live `cship` context% reading the checkwindow skill
// exposes, or a configured default). The dollar rate is derived from the
// snapshot's own measured blended $/token via EffectiveInputUSDPerMTok, so the
// figure stays honest to real usage rather than a hardcoded list price.

const (
	// DefaultCompactionPct is the context-fill fraction the AutoCompact
	// recommendation compacts at (~50% of the window). It is the reference line
	// the gauge draws and the target the "what compaction would save" figure uses.
	DefaultCompactionPct = 0.50

	// DefaultContextWindow is a conservative fallback model context window (tokens)
	// used only when the caller cannot supply one. Callers that know the model's
	// real window should always pass it.
	DefaultContextWindow int64 = 200_000
)

// HeadroomInput is the pure input to ComputeHeadroom.
type HeadroomInput struct {
	// FillTokens is the typical/observed context prefix (tokens) carried into a
	// turn — i.e. how full the window usually is when a request is sent.
	FillTokens int64
	// WindowTokens is the model's context window (tokens). Values <= 0 fall back to
	// DefaultContextWindow so the gauge always has a denominator.
	WindowTokens int64
	// InputUSDPerMTok is the effective dollar cost per 1M re-billed prefix tokens.
	// This is the price the whole prefix is charged at every turn; derive it from
	// real usage with EffectiveInputUSDPerMTok.
	InputUSDPerMTok float64
	// CompactionPct is the fill fraction (0..1) auto-compaction fires at. Values
	// <= 0 fall back to DefaultCompactionPct.
	CompactionPct float64
}

// HeadroomGauge is the fully-derived result of ComputeHeadroom: everything the
// render layer needs, already computed, with no further arithmetic required.
type HeadroomGauge struct {
	// FillTokens / WindowTokens are the (normalized) fill and window.
	FillTokens   int64
	WindowTokens int64
	// FillFraction is FillTokens/WindowTokens, clamped to 0..1.
	FillFraction float64
	// InputUSDPerMTok is the blended re-bill price used for the dollar figures.
	InputUSDPerMTok float64
	// CompactionPct is the (normalized) compaction threshold fraction.
	CompactionPct float64
	// CompactTokens is the fill the window would hold at the compaction line
	// (WindowTokens * CompactionPct).
	CompactTokens int64
	// ReBillPerTurnUSD is the cost of re-sending the whole current prefix once:
	// FillTokens/1e6 * InputUSDPerMTok.
	ReBillPerTurnUSD float64
	// CompactedReBillPerTurnUSD is the per-turn re-bill if context were held at the
	// compaction line instead (CompactTokens/1e6 * InputUSDPerMTok). When the fill
	// is already below the line this equals ReBillPerTurnUSD.
	CompactedReBillPerTurnUSD float64
	// SavingsPerTurnUSD is ReBillPerTurnUSD - CompactedReBillPerTurnUSD, clamped to
	// >= 0 — the per-turn dollars compaction would stop re-billing.
	SavingsPerTurnUSD float64
	// OverThreshold is true when the typical fill sits above the compaction line
	// (i.e. compaction would actively help).
	OverThreshold bool
	// HasData is false when there is nothing quantitative to show (no fill, no
	// window, or no price) so callers can omit the widget.
	HasData bool
}

// ComputeHeadroom is the PURE core: it normalizes the inputs, computes the fill
// fraction against the window, and prices the per-turn re-bill at the current
// fill and at the compaction line. It never returns a negative dollar figure and
// clamps the fill fraction to 0..1.
func ComputeHeadroom(in HeadroomInput) HeadroomGauge {
	window := in.WindowTokens
	if window <= 0 {
		window = DefaultContextWindow
	}
	fill := in.FillTokens
	if fill < 0 {
		fill = 0
	}

	compactPct := in.CompactionPct
	if compactPct <= 0 {
		compactPct = DefaultCompactionPct
	}
	if compactPct > 1 {
		compactPct = 1
	}

	frac := float64(fill) / float64(window)
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}

	price := in.InputUSDPerMTok
	if price < 0 {
		price = 0
	}

	compactTokens := int64(math.Round(float64(window) * compactPct))
	rebill := float64(fill) / 1e6 * price
	// Compaction only lowers the prefix; if the fill is already at/under the line,
	// the "compacted" cost is just the current cost (no savings to claim).
	compactedFill := fill
	if compactTokens < compactedFill {
		compactedFill = compactTokens
	}
	compactedRebill := float64(compactedFill) / 1e6 * price
	savings := rebill - compactedRebill
	if savings < 0 {
		savings = 0
	}

	return HeadroomGauge{
		FillTokens:                fill,
		WindowTokens:              window,
		FillFraction:              frac,
		InputUSDPerMTok:           price,
		CompactionPct:             compactPct,
		CompactTokens:             compactTokens,
		ReBillPerTurnUSD:          rebill,
		CompactedReBillPerTurnUSD: compactedRebill,
		SavingsPerTurnUSD:         savings,
		OverThreshold:             frac > compactPct,
		HasData:                   fill > 0 && window > 0,
	}
}

// EffectiveInputUSDPerMTok derives a blended, realized $-per-1M-token rate from
// the snapshot's measured lifetime usage (Total window): total cost ÷ total
// tokens, scaled to 1M. This keeps the re-bill figure honest to what the user
// actually pays rather than a hardcoded list price. It returns 0 when there is no
// measured usage, so ComputeHeadroom degrades to a token-only gauge (no dollars).
func EffectiveInputUSDPerMTok(s snapshot.Snapshot) float64 {
	tot := s.Windows.Total
	if tot.Tokens.TotalTokens <= 0 || tot.CostUSD <= 0 {
		return 0
	}
	return tot.CostUSD / float64(tot.Tokens.TotalTokens) * 1e6
}

// HeadroomFromSnapshot is the convenience constructor: it prices the gauge from
// the snapshot's own blended rate (EffectiveInputUSDPerMTok) and the caller's
// observed fill/window, using DefaultCompactionPct. Pass windowTokens <= 0 to use
// DefaultContextWindow.
func HeadroomFromSnapshot(s snapshot.Snapshot, fillTokens, windowTokens int64) HeadroomGauge {
	return ComputeHeadroom(HeadroomInput{
		FillTokens:      fillTokens,
		WindowTokens:    windowTokens,
		InputUSDPerMTok: EffectiveInputUSDPerMTok(s),
		CompactionPct:   DefaultCompactionPct,
	})
}

// headroomFillStyle picks the fill color by how full the window is relative to
// the compaction line: healthy (green) below the line, warm (amber) once past it,
// hot (red) as it approaches full. Degrades cleanly on no-color terminals.
func headroomFillStyle(g HeadroomGauge) func(...string) string {
	switch {
	case g.FillFraction >= 0.85:
		return heatStyle(0.6).Render // hot
	case g.OverThreshold:
		return warnStyle.Render
	default:
		return okStyle.Render
	}
}

// headroomBar renders a fixed-width gauge of the fill fraction with a caret ('┃')
// marking the compaction line, so the position relative to the threshold reads at
// a glance without color. width is the number of cells in the bar body.
func headroomBar(g HeadroomGauge, width int) string {
	if width < 8 {
		width = 8
	}
	fill := int(g.FillFraction*float64(width) + 0.5)
	if fill < 0 {
		fill = 0
	}
	if fill > width {
		fill = width
	}
	mark := int(g.CompactionPct*float64(width) + 0.5)
	if mark < 0 {
		mark = 0
	}
	if mark > width {
		mark = width
	}

	cells := make([]rune, width)
	for i := 0; i < width; i++ {
		if i < fill {
			cells[i] = '█'
		} else {
			cells[i] = '░'
		}
	}
	// Draw the compaction line as a caret in the bar body (unless it lands exactly
	// at the far edge, where there is no cell to overwrite).
	if mark < width {
		cells[mark] = '┃'
	}

	fillStyle := headroomFillStyle(g)
	filledPart := fillStyle(string(cells[:fill]))
	emptyPart := dimStyle.Render(string(cells[fill:]))
	return filledPart + emptyPart
}

// RenderHeadroomGauge renders the full multi-line gauge block for the interactive
// TUI: a headline (fill vs window), the bar with the compaction caret, the
// dollars re-billed per turn at this fill, and a threshold-aware verdict line
// (what compaction would save, or that headroom is healthy). It does NOT wrap
// itself in a panel box — the integrator places it inside an existing panel.
//
// Returns "" when the gauge has no data (no fill / no window), so the caller can
// omit the widget entirely.
func RenderHeadroomGauge(g HeadroomGauge, width int) string {
	if !g.HasData {
		return ""
	}
	barWidth := width - 2
	if barWidth < 8 {
		barWidth = 8
	}

	var b strings.Builder

	// Headline: typical fill vs window.
	title := panelTitleStyle.Render("Compaction headroom")
	fillInfo := fmt.Sprintf("%s / %s (%.0f%%)",
		fmtTokens(g.FillTokens), fmtTokens(g.WindowTokens), g.FillFraction*100)
	b.WriteString(title + dimStyle.Render(" · ") + valueStyle.Render(fillInfo) + "\n")

	// Bar with the compaction caret + an inline legend for the caret.
	b.WriteString(headroomBar(g, barWidth) + "\n")
	b.WriteString(dimStyle.Render(fmt.Sprintf("┃ = auto-compaction line (%.0f%%)", g.CompactionPct*100)) + "\n")

	// Dollars re-billed per turn at this fill.
	if g.InputUSDPerMTok > 0 {
		rebill := accentStyle.Render(fmtUSD(g.ReBillPerTurnUSD))
		rate := dimStyle.Render(fmt.Sprintf(" (blended %s / 1M tok)", fmtUSD(g.InputUSDPerMTok)))
		b.WriteString(dimStyle.Render("Re-billed per turn at this fill: ") + rebill + rate + "\n")
	} else {
		b.WriteString(dimStyle.Render("Re-bill $ unavailable — no measured spend yet.") + "\n")
	}

	// Threshold-aware verdict.
	b.WriteString(headroomVerdict(g))
	return b.String()
}

// headroomVerdict is the closing line: when the fill is over the compaction line
// it names the per-turn dollars compaction would stop re-billing; otherwise it
// reassures that headroom is healthy. Split out so tests/plain surfaces can reuse
// the wording.
func headroomVerdict(g HeadroomGauge) string {
	if g.OverThreshold {
		if g.InputUSDPerMTok > 0 && g.SavingsPerTurnUSD > 0 {
			return warnStyle.Render(fmt.Sprintf(
				"Over the %.0f%% line — compacting would cut re-bill to %s/turn, saving %s per turn.",
				g.CompactionPct*100,
				fmtUSD(g.CompactedReBillPerTurnUSD),
				fmtUSD(g.SavingsPerTurnUSD),
			))
		}
		return warnStyle.Render(fmt.Sprintf(
			"Over the %.0f%% line — enable auto-compaction to stop re-billing the excess prefix.",
			g.CompactionPct*100,
		))
	}
	return okStyle.Render(fmt.Sprintf(
		"Below the %.0f%% compaction line — headroom is healthy.", g.CompactionPct*100,
	))
}

// HeadroomHeadline is a compact one-line summary suitable for a status strip or a
// dense panel — e.g. "context ~62% · $0.18/turn re-billed · compact to save
// $0.06/turn". Returns "" when there is no data.
func HeadroomHeadline(g HeadroomGauge) string {
	if !g.HasData {
		return ""
	}
	parts := []string{fmt.Sprintf("context ~%.0f%%", g.FillFraction*100)}
	if g.InputUSDPerMTok > 0 {
		parts = append(parts, fmtUSD(g.ReBillPerTurnUSD)+"/turn re-billed")
		if g.OverThreshold && g.SavingsPerTurnUSD > 0 {
			parts = append(parts, "compact to save "+fmtUSD(g.SavingsPerTurnUSD)+"/turn")
		}
	}
	return strings.Join(parts, " · ")
}

// HeadroomView is the one-call convenience the integrator wires into a panel: it
// builds the gauge from the model's snapshot (blended rate) plus the caller's
// observed fill/window and renders it at the given width. Pass windowTokens <= 0
// to use DefaultContextWindow. Returns "" when there is nothing to show.
func (m Model) HeadroomView(fillTokens, windowTokens int64, width int) string {
	g := HeadroomFromSnapshot(m.snap, fillTokens, windowTokens)
	return RenderHeadroomGauge(g, width)
}
