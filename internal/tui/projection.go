package tui

import (
	"fmt"
	"strings"

	"tokenomics/internal/core/snapshot"
)

// Selection is a MENU-level concept distinct from detection: pressing space marks
// a recommendation as "selected to add" (a what-if the user is assembling),
// independent of whether it is already detected present/active. The Projection
// panel then shows what applying the currently-selected-but-not-yet-active recs
// would do to the compounding tokenomics multiplier. Applying is a MOCK this
// phase (no install/enable — AGENTS.md rule #3); submit only shows placeholder
// text.

// toggleMenuSelection flips the currently-highlighted menu recommendation's
// selected state. It clones the selection set (the model is passed by value but
// maps are references) and clears any stale mock-submit notice.
func (m Model) toggleMenuSelection() Model {
	if m.menuIdx < 0 || m.menuIdx >= len(m.snap.Catalog) {
		return m
	}
	id := m.snap.Catalog[m.menuIdx].ID
	next := cloneOnSet(m.selected)
	if next[id] {
		delete(next, id)
	} else {
		next[id] = true
	}
	m.selected = next
	m.submitNotice = ""
	return m
}

// submitMock is the placeholder "submit to apply" action: with at least one rec
// selected-to-add it shows a mock notice and performs NO install/enable/change
// (that is a later scope). With nothing to add it is a no-op.
func (m Model) submitMock() Model {
	if len(m.selectedToAdd()) == 0 {
		return m
	}
	m.submitNotice = "✔ submit is a mock this phase — nothing was installed, enabled, or changed (apply lands later)"
	return m
}

// selectedToAdd is the ordered list of recommendations the user has selected that
// are NOT already detected present/active — the set the Projection panel would
// "add". Already-active selections are excluded so they never inflate the
// projection (an active rec is already in the current multiplier).
func (m Model) selectedToAdd() []snapshot.CatalogEntry {
	var out []snapshot.CatalogEntry
	for _, e := range m.snap.Catalog {
		if m.selected[e.ID] && !e.Present {
			out = append(out, e)
		}
	}
	return out
}

// selectedActive is the ordered list of selected recommendations that are ALREADY
// detected active — the ones that add nothing to project (they are already in the
// current multiplier). It drives the "already active" projection note so a space
// press on an active rec still gives visible feedback.
func (m Model) selectedActive() []snapshot.CatalogEntry {
	var out []snapshot.CatalogEntry
	for _, e := range m.snap.Catalog {
		if m.selected[e.ID] && e.Present {
			out = append(out, e)
		}
	}
	return out
}

// projectedOnSet is the on/off set the projection scores: the currently-active
// (detected present) recs UNION the selected recs. This is what the projected
// tokenomics multiplier is computed over (VAL-ECON-002 seam via columnMultiplier).
func (m Model) projectedOnSet() map[string]bool {
	on := currentOnSet(m.snap)
	for id, sel := range m.selected {
		if sel {
			on[id] = true
		}
	}
	return on
}

// projectionDelta computes the current multiplier, the projected multiplier for
// {active ∪ selected}, and the projected $/mo saving — on ONE consistent basis
// (columnMultiplier over the active set vs the active∪selected set). BOTH the
// pinned Projection panel and the value-mode status line read this single source,
// so the two surfaces can never drift apart (they previously computed the $/mo
// against different bases — the panel vs Rating.TokenomicsMultiplier — and
// disagreed). ok is false when nothing new is selected-to-add. savingsUSD is 0
// when there is no measured spend or no upside.
func (m Model) projectionDelta() (curMult, projMult, savingsUSD float64, ok bool) {
	if len(m.selectedToAdd()) == 0 {
		return 0, 0, 0, false
	}
	curMult = columnMultiplier(m.snap, currentOnSet(m.snap))
	projMult = columnMultiplier(m.snap, m.projectedOnSet())
	if monthly := monthlySpendUSD(m.snap); monthly > 0 && projMult > curMult {
		savingsUSD = monthly * (1 - curMult/projMult)
	}
	return curMult, projMult, savingsUSD, true
}

// projectionView renders the color-distinct, full-width "Projection" panel pinned
// in the bottom region (directly above the footer/status bar; see composeScreen)
// while ≥1 selected rec is not yet active. It shows (a) the
// to-be-added recs by name, each in its own color; (b) the compounding formula
// with each factor color-matched to its rec; (c) the projected tokenomics × over
// {active ∪ selected} and the projected $ savings vs the current state; and (d) a
// subtle toggle/submit hint. Returns "" when there is nothing to project.
func (m Model) projectionView() string {
	toAdd := m.selectedToAdd()
	if len(toAdd) == 0 {
		// Every space-press gives feedback: when the only selections are recs that are
		// already active, show a note rather than nothing (so the panel still appears).
		if active := m.selectedActive(); len(active) > 0 {
			return m.projectionActiveNote(active)
		}
		return ""
	}

	addOn := map[string]bool{}
	for _, e := range toAdd {
		addOn[e.ID] = true
	}
	// curMult/projMult/savings come from the shared projectionDelta so this panel and
	// the value-mode status line always show the SAME numbers.
	curMult, projMult, savings, _ := m.projectionDelta()
	addMult := columnMultiplier(m.snap, addOn)

	var b strings.Builder
	b.WriteString(projTitleStyle.Render(fmt.Sprintf("Projection — %d selected to add", len(toAdd))) + "\n")

	// (a) to-be-added recs, each in its own color.
	names := make([]string, len(toAdd))
	for i, e := range toAdd {
		names[i] = projFactorStyle(i).Render("＋ " + e.Title)
	}
	b.WriteString(strings.Join(names, dimStyle.Render("   ")) + "\n")

	// (b) compounding formula, each factor color-matched to its rec.
	factors := make([]string, len(toAdd))
	for i, e := range toAdd {
		factors[i] = projFactorStyle(i).Render("×" + fmtMult(e.EffectiveMult()))
	}
	formula := strings.Join(factors, dimStyle.Render(" × ")) +
		dimStyle.Render(" = ") + accentStyle.Render("×"+fmtMult(addMult))
	b.WriteString(formula + "\n")

	// (c) projected tokenomics × over {active ∪ selected} + projected $ savings.
	proj := dimStyle.Render("tokenomics ") +
		valueStyle.Render("×"+fmtMult(curMult)) +
		dimStyle.Render(" → ") +
		projTitleStyle.Render("×"+fmtMult(projMult))
	if savings > 0 {
		proj += "   " + okStyle.Render("≈ "+fmtUSD(savings)+"/mo") +
			" " + dimStyle.Render("potential vs current (est)")
	}
	b.WriteString(proj + "\n")

	// (d) hint + any mock-submit notice.
	if m.submitNotice != "" {
		b.WriteString(okStyle.Render(m.submitNotice) + "\n")
	}
	b.WriteString(dimStyle.Render("space=toggle · s=submit to apply (mock, later)"))

	// The Projection panel spans the FULL terminal width and is pinned directly
	// above the status bar (VAL-PROJECTION-PIN-001). lipgloss Width() is the total
	// rendered width (border included), so Width(m.width) fills the whole row;
	// degrade to the natural width before the first size event.
	box := projBoxStyle
	if m.width > 2 {
		box = box.Width(m.width)
	}
	return box.Render(b.String())
}

// projectionActiveNote renders the full-width "already active" variant of the
// Projection panel: shown when the user space-selects recommendations that are
// ALREADY active (so there is nothing new to project). It confirms the selection
// and explains that those recs are already folded into the current ×N baseline —
// giving visible feedback for every space-press.
func (m Model) projectionActiveNote(active []snapshot.CatalogEntry) string {
	curMult := columnMultiplier(m.snap, currentOnSet(m.snap))

	var b strings.Builder
	b.WriteString(projTitleStyle.Render(fmt.Sprintf("Projection — %d selected (already active)", len(active))) + "\n")

	names := make([]string, len(active))
	for i, e := range active {
		names[i] = okStyle.Render("● " + e.Title)
	}
	b.WriteString(strings.Join(names, dimStyle.Render("   ")) + "\n")

	b.WriteString(okStyle.Render("✓ already active") +
		dimStyle.Render(" — no additional projection (already in your ") +
		accentStyle.Render("×"+fmtMult(curMult)) +
		dimStyle.Render(" baseline)"))

	box := projBoxStyle
	if m.width > 2 {
		box = box.Width(m.width)
	}
	return box.Render(b.String())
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
