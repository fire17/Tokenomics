package tui

import (
	"fmt"
	"strings"

	"tokenomics/internal/core/snapshot"
)

// EFFECTIVE ACTIVE SET (recstate #11 R2/R3/R4). The menu SPACE key is a LIVE
// active-toggle: it activates/deactivates an AVAILABLE (detected-present) rec in the
// user-adjustable EFFECTIVE ACTIVE SET, and every tokenomics figure recomputes from
// that set through the SAME compounding seam the engine uses (economics.MultiplierSet
// via engine.EffectiveMultiplier / columnMultiplier). This REPLACES the old
// "select-to-add → projection" model (#23): there is no separate what-if set anymore
// — toggling moves the real numbers, and the panel below is a compact effective-×
// summary. The compare view keeps its own INDEPENDENT scenarios (VAL-COMPARE-*).

// effectiveOnSet is THE live effective active recommendation set (R3):
//
//	(detected-present MINUS effDeactivated) UNION effActivated
//
// It drives every tokenomics figure — the top-bar ×, the banner SCORE color, the
// effective-× summary panel, and the compare CURRENT baseline — so a SPACE toggle
// updates all of them at once. With no user overrides it equals currentOnSet(m.snap)
// (the detected set), so a fresh model renders exactly as detection.
func (m Model) effectiveOnSet() map[string]bool {
	on := map[string]bool{}
	for _, e := range m.snap.Catalog {
		if (e.Present && !m.effDeactivated[e.ID]) || m.effActivated[e.ID] {
			on[e.ID] = true
		}
	}
	return on
}

// recActive reports whether a rec is in the EFFECTIVE ACTIVE SET (green dot). It is
// the per-rec form of effectiveOnSet used by the menu dot and the SPACE toggle.
func (m Model) recActive(e snapshot.CatalogEntry) bool {
	return (e.Present && !m.effDeactivated[e.ID]) || m.effActivated[e.ID]
}

// effToggled reports whether the user has adjusted the effective set away from the
// detected set with SPACE (any override present). It gates the "recompute live"
// paths so an untouched model is byte-identical to detection.
func (m Model) effToggled() bool {
	return len(m.effActivated) > 0 || len(m.effDeactivated) > 0
}

// detectedMult is the compounding tokenomics × of the DETECTED active set — the
// baseline every effective delta is measured against, computed on the SAME basis as
// effectiveMult so the two never drift.
func (m Model) detectedMult() float64 {
	return columnMultiplier(m.snap, currentOnSet(m.snap))
}

// effectiveMult is the compounding tokenomics × of the live EFFECTIVE ACTIVE SET
// (R3), recomputed through the engine seam (columnMultiplier → engine.EffectiveMultiplier).
func (m Model) effectiveMult() float64 {
	return columnMultiplier(m.snap, m.effectiveOnSet())
}

// headlineMult is the tokenomics × the header/banner render: the recomputed
// effective × once the user has toggled the set, else the authoritative
// snapshot.Rating.TokenomicsMultiplier (the engine's detected figure) so an untouched
// model is unchanged.
func (m Model) headlineMult() float64 {
	if m.effToggled() {
		return m.effectiveMult()
	}
	return m.snap.Rating.TokenomicsMultiplier
}

// effectiveSnap is the snapshot with its headline tokenomics × swapped for the live
// effective × (R3), so the top-bar KPI strip and any snapshot-driven surface reflect
// the user's toggles. It is a shallow value copy (Snapshot is a value; Rating is a
// value field), so mutating the copy never touches the model's snapshot. When nothing
// is toggled it returns the snapshot unchanged.
func (m Model) effectiveSnap() snapshot.Snapshot {
	if !m.effToggled() {
		return m.snap
	}
	s := m.snap
	s.Rating.TokenomicsMultiplier = m.effectiveMult()
	return s
}

// toggleActive flips the focused rec's EFFECTIVE ACTIVE state (R2): GREEN(active)→
// WHITE(inactive) drops its multiplier from the effective set; WHITE(available-
// inactive)→GREEN(active) adds it back. A not-available (not detected present) rec is
// a NO-OP with a brief "not installed" note. It clones the override maps (the model is
// passed by value but maps are references) and clears any stale notice.
func (m Model) toggleActive() Model {
	e, ok := m.focusedEntry()
	if !ok {
		return m
	}
	m.submitNotice = ""
	if !e.Present {
		// ○ not-available → no-op, with a brief hint (R2).
		m.toggleNote = e.Title + " is not installed — nothing to toggle"
		return m
	}
	m.toggleNote = ""
	act := cloneOnSet(m.effActivated)
	deact := cloneOnSet(m.effDeactivated)
	if m.recActive(e) {
		// GREEN → WHITE: deactivate (remove its multiplier from the effective set).
		delete(act, e.ID)
		deact[e.ID] = true
	} else {
		// WHITE → GREEN: (re)activate.
		act[e.ID] = true
		delete(deact, e.ID)
	}
	m.effActivated, m.effDeactivated = act, deact
	return m
}

// activeEffectiveRecs is the catalog-ordered list of recs in the EFFECTIVE ACTIVE SET
// — the factors the summary panel compounds.
func (m Model) activeEffectiveRecs() []snapshot.CatalogEntry {
	on := m.effectiveOnSet()
	var out []snapshot.CatalogEntry
	for _, e := range m.snap.Catalog {
		if on[e.ID] {
			out = append(out, e)
		}
	}
	return out
}

// projectionDelta reports the detected baseline ×, the live effective ×, and the
// live $/mo delta of the user's toggles, on ONE consistent basis (columnMultiplier
// over the detected set vs the effective set). BOTH the effective-× summary panel and
// the value-mode status line read this single source, so the two surfaces can never
// drift. ok is false when the user has not toggled anything (effective == detected).
// savingsUSD is 0 when there is no measured spend or the toggles do not raise the ×.
func (m Model) projectionDelta() (detMult, effMult, savingsUSD float64, ok bool) {
	if !m.effToggled() {
		return 0, 0, 0, false
	}
	detMult = m.detectedMult()
	effMult = m.effectiveMult()
	if monthly := monthlySpendUSD(m.snap); monthly > 0 && effMult > detMult {
		savingsUSD = monthly * (1 - detMult/effMult)
	}
	return detMult, effMult, savingsUSD, true
}

// projectionView renders the compact, color-distinct EFFECTIVE-SET summary panel
// pinned above the footer/status bar (R4) whenever the user has toggled the effective
// active set (or there is a transient notice/hint to show). It names the active recs,
// shows the compounding formula, and the live effective × versus the detected baseline
// plus the live $/mo delta — so a SPACE toggle's effect on the REAL numbers is visible.
// Returns "" when nothing is toggled and there is no notice.
func (m Model) projectionView() string {
	if !m.effToggled() {
		// Every SPACE press still gives feedback: surface a transient note/notice even
		// when the set is unchanged (e.g. a no-op toggle on a not-available rec).
		if note := m.effNoticeLine(); note != "" {
			box := projBoxStyle
			if m.width > 2 {
				box = box.Width(m.width)
			}
			return box.Render(note)
		}
		return ""
	}

	det, eff, savings, _ := m.projectionDelta()
	active := m.activeEffectiveRecs()

	var b strings.Builder
	b.WriteString(projTitleStyle.Render(fmt.Sprintf("Effective set — %d active", len(active))) + "\n")

	// (a) active recs, each in its own color.
	if len(active) > 0 {
		names := make([]string, len(active))
		for i, e := range active {
			names[i] = projFactorStyle(i).Render("● " + e.Title)
		}
		b.WriteString(strings.Join(names, dimStyle.Render("   ")) + "\n")

		// (b) compounding formula, each factor color-matched to its rec.
		factors := make([]string, len(active))
		for i, e := range active {
			factors[i] = projFactorStyle(i).Render("×" + fmtMult(e.EffectiveMult()))
		}
		formula := strings.Join(factors, dimStyle.Render(" × ")) +
			dimStyle.Render(" = ") + accentStyle.Render("×"+fmtMult(eff))
		b.WriteString(formula + "\n")
	} else {
		b.WriteString(dimStyle.Render("(no recommendations active — baseline ×1)") + "\n")
	}

	// (c) live effective × versus the detected baseline + live $ delta. Deactivating a
	// detected rec LOWERS the × (the effective set can only trim the detected set), so
	// the $ figure is the monthly cost FORGONE by turning value off (real numbers move).
	line := dimStyle.Render("tokenomics ") +
		dimStyle.Render("detected ") + valueStyle.Render("×"+fmtMult(det)) +
		dimStyle.Render(" → ") + projTitleStyle.Render("effective ×"+fmtMult(eff))
	if savings > 0 {
		line += "   " + okStyle.Render("≈ "+fmtUSD(savings)+"/mo") +
			" " + dimStyle.Render("potential vs detected (est)")
	} else if eff < det {
		if monthly := monthlySpendUSD(m.snap); monthly > 0 && eff > 0 {
			extra := monthly * (det/eff - 1)
			line += "   " + warnStyle.Render("≈ +"+fmtUSD(extra)+"/mo") +
				" " + dimStyle.Render("forgone by deactivating (est)")
		}
	}
	b.WriteString(line + "\n")

	// (d) hint + any transient notice.
	if note := m.effNoticeLine(); note != "" {
		b.WriteString(note + "\n")
	}
	b.WriteString(dimStyle.Render("space=toggle active · numbers are live"))

	box := projBoxStyle
	if m.width > 2 {
		box = box.Width(m.width)
	}
	return box.Render(b.String())
}

// effNoticeLine is the transient feedback line for the summary panel: the authoring
// "saved" notice, or the brief "not installed" hint after a SPACE on a not-available
// rec. Empty when there is nothing to say.
func (m Model) effNoticeLine() string {
	switch {
	case m.submitNotice != "":
		return okStyle.Render(m.submitNotice)
	case m.toggleNote != "":
		return dimStyle.Render(m.toggleNote)
	default:
		return ""
	}
}

// monthlySpendUSD is the user's recent monthly spend from the snapshot (the 1M
// window, falling back to the all-time total when the month window is empty). It
// is the honest anchor for the snapshot-derived $ potential callouts.
func monthlySpendUSD(s snapshot.Snapshot) float64 {
	if s.Windows.Month.CostUSD > 0 {
		return s.Windows.Month.CostUSD
	}
	return s.Windows.Total.CostUSD
}

// potentialSavingsUSD is a caveated, snapshot-derived $/month estimate for a
// single method: applying its effective multiplier to the user's monthly spend
// (spend − spend ÷ ×). It is a speculative DISPLAY estimate derived from real
// snapshot numbers — never an asserted realized saving (the multiplier itself is
// a configurable estimate). Returns 0 when there is no spend or no leverage.
func potentialSavingsUSD(s snapshot.Snapshot, mult float64) float64 {
	monthly := monthlySpendUSD(s)
	if monthly <= 0 || mult <= 1 {
		return 0
	}
	return monthly * (1 - 1/mult)
}
