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

// projectionView renders the color-distinct "Projection" panel shown just above
// the status bar while ≥1 selected rec is not yet active. It shows (a) the
// to-be-added recs by name, each in its own color; (b) the compounding formula
// with each factor color-matched to its rec; (c) the projected tokenomics × over
// {active ∪ selected} and the projected $ savings vs the current state; and (d) a
// subtle toggle/submit hint. Returns "" when there is nothing to project.
func (m Model) projectionView() string {
	toAdd := m.selectedToAdd()
	if len(toAdd) == 0 {
		return ""
	}

	curOn := currentOnSet(m.snap)
	addOn := map[string]bool{}
	for _, e := range toAdd {
		addOn[e.ID] = true
	}
	curMult := columnMultiplier(m.snap, curOn)
	projMult := columnMultiplier(m.snap, m.projectedOnSet())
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
	if monthly := monthlySpendUSD(m.snap); monthly > 0 && projMult > curMult {
		savings := monthly * (1 - curMult/projMult)
		if savings > 0 {
			proj += "   " + okStyle.Render("≈ "+fmtUSD(savings)+"/mo") +
				" " + dimStyle.Render("potential vs current (est)")
		}
	}
	b.WriteString(proj + "\n")

	// (d) hint + any mock-submit notice.
	if m.submitNotice != "" {
		b.WriteString(okStyle.Render(m.submitNotice) + "\n")
	}
	b.WriteString(dimStyle.Render("space=toggle · s=submit to apply (mock, later)"))

	return projBoxStyle.Render(b.String())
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
