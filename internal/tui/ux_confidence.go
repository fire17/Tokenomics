package tui

import (
	"fmt"
	"strings"

	"tokenomics/internal/core/snapshot"
)

// ux_confidence.go implements UX backlog item #5 — "Confidence-Aware Savings
// Range". It folds a recommendation's confidence label (high/med/low) into a
// low/expected/high savings band so uncertainty lives INSIDE the number rather
// than in a footnote — e.g. "$120–$340 saved (best est. $210)". This protects
// the tool's honesty invariant: a low-confidence estimate visibly widens instead
// of implying false precision.
//
// The core (ConfidenceBandFor) is a PURE function — confidence string + expected
// savings → band — with no dependency on Model, styles, or terminal state, so it
// is trivially testable and reusable. The render helpers layer the existing
// package styles/formatters on top.

// Confidence is the normalized confidence level of a savings estimate. The raw
// snapshot label (CatalogEntry.Confidence / MethodStatus.Confidence) is a free
// string; NormalizeConfidence collapses it to one of these.
type Confidence int

const (
	// ConfUnknown is the honest default for a missing/unrecognized label. It is
	// treated as the WIDEST band (same spread as low) so an unlabeled estimate
	// never reads as more precise than it is.
	ConfUnknown Confidence = iota
	// ConfLow is a low-confidence label — the band stays wide.
	ConfLow
	// ConfMedium is a medium-confidence label — a moderately tight band.
	ConfMedium
	// ConfHigh is a high-confidence label — the tightest band.
	ConfHigh
)

// bandSpread is the fractional half-width of the band for each confidence level:
// the band runs expected*(1-spread) … expected*(1+spread). Higher confidence →
// tighter band; low/unknown → wide. These are deliberate DISPLAY heuristics that
// encode "how much to trust the point estimate", not measured error bars.
func (c Confidence) bandSpread() float64 {
	switch c {
	case ConfHigh:
		return 0.20
	case ConfMedium:
		return 0.40
	case ConfLow:
		return 0.65
	default: // ConfUnknown — as wide as low, never tighter.
		return 0.65
	}
}

// Label is the short human label for the confidence level, matching the raw
// snapshot vocabulary ("high"/"med"/"low"/"unknown").
func (c Confidence) Label() string {
	switch c {
	case ConfHigh:
		return "high"
	case ConfMedium:
		return "med"
	case ConfLow:
		return "low"
	default:
		return "unknown"
	}
}

// NormalizeConfidence maps a raw snapshot confidence string to a Confidence.
// It is case-insensitive and accepts the common spellings ("medium"/"med",
// "hi"/"high", etc.); anything unrecognized (including "") becomes ConfUnknown.
func NormalizeConfidence(raw string) Confidence {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "high", "hi", "h":
		return ConfHigh
	case "med", "medium", "mid", "m":
		return ConfMedium
	case "low", "lo", "l":
		return ConfLow
	default:
		return ConfUnknown
	}
}

// ConfidenceBand is a low/expected/high savings band derived from a point
// estimate and a confidence level. All three are $/month figures on the same
// basis as the caller's expected input. Expected is the unchanged point estimate;
// Low/High bracket it by the confidence-driven spread (Low clamped at ≥0).
type ConfidenceBand struct {
	Confidence Confidence
	Low        float64
	Expected   float64
	High       float64
}

// HasRange reports whether the band actually spans a range (Expected > 0 and a
// non-degenerate spread). A zero/near-zero expected estimate collapses to no
// range, and callers can fall back to a bare "$0.00" or omit the widget.
func (b ConfidenceBand) HasRange() bool {
	return b.Expected > 0 && b.High > b.Low
}

// ConfidenceBandFor is the PURE core: given a raw confidence label and an
// expected (point-estimate) $ saving, it returns the low/expected/high band. A
// non-positive expected yields a zero band (Low=Expected=High=expected clamped
// to ≥0) so callers never surface a negative or fabricated range.
func ConfidenceBandFor(rawConfidence string, expected float64) ConfidenceBand {
	return confidenceBand(NormalizeConfidence(rawConfidence), expected)
}

// confidenceBand is ConfidenceBandFor with an already-normalized level (shared
// by the entry/snapshot convenience wrappers to avoid re-parsing the label).
func confidenceBand(c Confidence, expected float64) ConfidenceBand {
	if expected <= 0 {
		return ConfidenceBand{Confidence: c, Low: 0, Expected: 0, High: 0}
	}
	spread := c.bandSpread()
	low := expected * (1 - spread)
	if low < 0 {
		low = 0
	}
	return ConfidenceBand{
		Confidence: c,
		Low:        low,
		Expected:   expected,
		High:       expected * (1 + spread),
	}
}

// ConfidenceBandForEntry builds the band for a single catalog recommendation:
// it reads the entry's own Confidence label and derives the expected $/month
// saving from the snapshot's monthly spend and the rec's effective multiplier
// (the same honest, snapshot-derived estimate potentialSavingsUSD produces for
// the projection/callout surfaces). Returns a zero band when there is no spend
// or no leverage.
func ConfidenceBandForEntry(s snapshot.Snapshot, e snapshot.CatalogEntry) ConfidenceBand {
	expected := potentialSavingsUSD(s, e.EffectiveMult())
	return confidenceBand(NormalizeConfidence(e.Confidence), expected)
}

// FormatConfidenceBand renders the band as a plain (uncolored) string, e.g.
// "$120.00–$340.00 saved (best est. $210.00)". When the band has no real range
// (zero/negligible expected) it degrades to a single "$X saved" figure. This is
// the format the headless/plain surfaces and tests can rely on.
func FormatConfidenceBand(b ConfidenceBand) string {
	if !b.HasRange() {
		return fmt.Sprintf("%s saved", fmtUSD(b.Expected))
	}
	return fmt.Sprintf("%s–%s saved (best est. %s)",
		fmtUSD(b.Low), fmtUSD(b.High), fmtUSD(b.Expected))
}

// confidenceStyleFor maps a confidence level to a package style so the band's
// confidence tag reads at a glance: high=green(ok), med=amber(warn), low/unknown
// =dim. It reuses the shipped palette so it degrades cleanly on no-color terms.
func confidenceStyleFor(c Confidence) func(...string) string {
	switch c {
	case ConfHigh:
		return okStyle.Render
	case ConfMedium:
		return warnStyle.Render
	default:
		return dimStyle.Render
	}
}

// RenderConfidenceBand renders the band as a single styled line for the
// interactive TUI: the range in value/accent styling, the point estimate as the
// accented headline, and a confidence tag colored by level — e.g.
// "$120–$340 saved · best est. $210 · conf: med". When there is no real range it
// shows just the estimate plus the confidence tag. Returns "" for a fully empty
// band (no confidence signal and no savings) so a caller can omit the widget.
func RenderConfidenceBand(b ConfidenceBand) string {
	tag := confidenceStyleFor(b.Confidence)("conf: " + b.Confidence.Label())

	if !b.HasRange() {
		if b.Expected <= 0 {
			// Nothing quantitative to show beyond the confidence signal; still surface
			// the tag so the label the menu already renders stays meaningful.
			return dimStyle.Render("no measured savings · ") + tag
		}
		return accentStyle.Render(fmtUSD(b.Expected)+" saved") +
			dimStyle.Render(" · ") + tag
	}

	rangeStr := valueStyle.Render(fmtUSD(b.Low)) +
		dimStyle.Render("–") +
		valueStyle.Render(fmtUSD(b.High)) +
		dimStyle.Render(" saved")
	best := dimStyle.Render(" · best est. ") + accentStyle.Render(fmtUSD(b.Expected))
	return rangeStr + best + dimStyle.Render(" · ") + tag
}

// RenderEntryConfidenceBand is the one-call convenience for a menu/detail row:
// build the band for the focused catalog entry and render it. Returns "" when
// the entry has no confidence signal and no savings, so callers can conditionally
// append it under a recommendation's blurb without leaving an empty line.
func RenderEntryConfidenceBand(s snapshot.Snapshot, e snapshot.CatalogEntry) string {
	b := ConfidenceBandForEntry(s, e)
	if b.Confidence == ConfUnknown && b.Expected <= 0 {
		return ""
	}
	return RenderConfidenceBand(b)
}
