package tui

import (
	"strings"

	"tokenomics/internal/core/tips"
)

// notesView renders the SELECTED-ITEM NOTES region of the bottom cluster: the
// focused recommendation's title + saved economics on a header line, then its
// rationale (falling back to the formula, then the blurb) WORD-WRAPPED full width
// across as many lines as it needs — no truncation. This is the content that used
// to be crammed into the single-line status bar. Returns "" when nothing is focused
// (e.g. the dashboard), so the region is simply absent there.
func (m Model) notesView() string {
	e, ok := m.focusedEntry()
	if !ok {
		return ""
	}
	conf := e.Confidence
	if conf == "" {
		conf = "—"
	}
	header := valueStyle.Render(e.Title) + "  " +
		accentStyle.Render("×"+fmtMult(e.EffectiveMult())) +
		dimStyle.Render(" · conf "+conf)
	if pot := potentialSavingsUSD(m.snap, e.EffectiveMult()); pot > 0 {
		header += dimStyle.Render(" · ") + okStyle.Render("≈"+fmtUSD(pot)+"/mo (est)")
	}

	why := strings.TrimSpace(e.Rationale)
	if why == "" {
		why = strings.TrimSpace(e.Formula)
	}
	if why == "" {
		why = strings.TrimSpace(e.Blurb)
	}
	// #5 Confidence-Aware Savings Range: augment the bare conf/savings callout with a
	// quantitative low–expected–high band (derived on the same basis as the callout, so
	// it never drifts). Returns "" when there is no signal, so it is skipped cleanly.
	if band := RenderEntryConfidenceBand(m.snap, e); band != "" {
		header += "\n" + band
	}
	if why == "" {
		return header
	}
	w := m.width
	if w < 1 {
		w = 80
	}
	// lipgloss word-wraps to the given width (ANSI-aware), so the full rationale
	// shows across multiple lines rather than being cut off.
	body := valueStyle.Width(w).Render(why)
	return header + "\n" + body
}

// currentTip returns the tip at cycle index idx (wrapping) from the core tips
// catalog, or "" when there are no tips.
func currentTip(idx int) string {
	n := len(tips.Tips)
	if n == 0 {
		return ""
	}
	return tips.Tips[((idx%n)+n)%n]
}

// tipView renders the short rotating TIPS/HINT line of the bottom cluster. The tip
// is stable per session (seeded from the profile in Run) so it does not flicker
// between frames; it rotates deterministically across launches and on the 'T' key.
// Returns "" when tips are hidden ('H') or the tips catalog is empty. A subtle DIM
// affordance ("T next · H hide") is appended so the controls stay discoverable.
func (m Model) tipView() string {
	if m.tipsDisabled {
		return ""
	}
	t := currentTip(m.tipIdx)
	if t == "" {
		return ""
	}
	return accentStyle.Render("tip") + dimStyle.Render(" · "+t) +
		dimStyle.Render("  ·  T next · H hide")
}
