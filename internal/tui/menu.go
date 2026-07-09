package tui

import (
	"fmt"
	"strings"

	"tokenomics/internal/core/recoverride"
	"tokenomics/internal/core/snapshot"
)

// categoryTitle maps a catalog category to its menu section header, preserving
// the biggest-savings-first grouping (VAL-MENU-001).
func categoryTitle(cat string) string {
	switch cat {
	case "method":
		return "Top methods (biggest savings)"
	case "skill":
		return "No-brainer skills"
	case "super-tool":
		return "Super tools"
	case "extended":
		return "Extended (data-only)"
	default:
		return cat
	}
}

// menuView renders the full recommendation catalog biggest-savings-first,
// grouped by category, with the selected row highlighted and each row's
// detection-driven presence mark/label (VAL-MENU-001 / VAL-MENU-GREEN-001).
func (m Model) menuView() string {
	// Scope one-liners duplicate what the details side-panel shows, and rows wide
	// enough to carry them would push the panel below its width gate on a typical
	// terminal. So the row scope appears only when the split does NOT: panel showing
	// → lean rows (description lives in the panel); panel hidden → scope-full rows.
	return m.menuViewScoped(!m.splitLayout())
}

// splitLayout reports whether the menu currently renders as list + side panel —
// exactly the condition menuBodyView side-splits on.
func (m Model) splitLayout() bool {
	return m.detailsShown() && m.wideEnoughForSplit()
}

// menuViewScoped renders the list with or without the per-row scope segment. The
// split width gate measures the scope-LESS variant (the layout it would produce),
// so the gate and the render can never disagree.
func (m Model) menuViewScoped(includeScope bool) string {
	var b strings.Builder
	b.WriteString(panelTitleStyle.Render("Recommendations — biggest savings first") + "\n")
	if m.reordering {
		b.WriteString(accentStyle.Render("⇕ REORDER") + " " + dimStyle.Render("↑/↓ move · cross a section header to switch category · r/enter set · esc cancel") + "\n")
	} else {
		b.WriteString(dimStyle.Render("● active · ● available (space toggles) · ○ not installed · m set status · enter open · r reorder") + "\n")
	}

	if len(m.snap.Catalog) == 0 {
		b.WriteString("\n  " + dimStyle.Render("(catalog empty)"))
		return b.String()
	}

	// The grouped, categorized layout is kept in reorder mode too (same UI — no
	// condensing): section headers stay, and because a boundary-crossing move makes
	// the held rec adopt the destination section (reorderMove), the groups remain
	// contiguous and a rec visibly moves between categories as it's dragged.
	lastCat := ""
	for i, e := range m.snap.Catalog {
		if e.Category != lastCat {
			b.WriteString("\n" + labelStyle.Render(categoryTitle(e.Category)) + "\n")
			lastCat = e.Category
		}
		b.WriteString(m.menuRow(i, e, includeScope) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// menuRow renders one catalog row: cursor, presence mark, title, and the token
// multiplier (+ savings % and, when includeScope, the scope one-liner). The title
// is green when the item is active.
func (m Model) menuRow(i int, e snapshot.CatalogEntry, includeScope bool) string {
	eff := m.effectiveFor(e)
	glyph, gStyle := recStatusDot(eff)

	cursor := "  "
	if i == m.menuIdx {
		if m.reordering {
			cursor = accentStyle.Render("⇕ ") // held row being dragged
		} else {
			cursor = accentStyle.Render("▶ ")
		}
	}

	titleStyle := valueStyle
	if eff.Effective == recoverride.StatusActive {
		titleStyle = okStyle // active (detected OR user-set) → green title
	}

	// Style the plain-padded title so the trailing multiplier column lines up
	// regardless of ANSI byte count (padding on a styled string would break). The old
	// [ ]/[x] select box is gone (recstate #11 R1) — the 3-state DOT (green/white/dim)
	// IS the row's whole state, and the status WORD stays dropped (#43): the dot's
	// glyph + color convey it, so the row carries only the EFFECTIVE tokenomics ×.
	title := titleStyle.Render(fmt.Sprintf("%-44s", e.Title))
	// Row meta: · ×M · NN% · <scope>. The savings % is derived once (SavingsPercent
	// off EffectiveMult) and the scope is dim catalog text. Every separator sits in
	// a fixed column across ALL rows: the title is padded (above), ×M is padded to
	// 4 runes, and the %-segment is either " · NN%" or the same-width blank so the
	// scope dot never drifts on ×1-baseline rows.
	seg := fmt.Sprintf("· ×%-4s", fmtMult(e.EffectiveMult()))
	if s := e.SavingsPercent(); s > 0 {
		seg += fmt.Sprintf(" · %2d%%", s)
	} else {
		seg += strings.Repeat(" ", 6)
	}
	if sc := strings.TrimSpace(e.Scope); includeScope && sc != "" {
		seg += " · " + sc
	}
	meta := dimStyle.Render(strings.TrimRight(seg, " "))
	return cursor + gStyle.Render(glyph) + " " + title + "  " + meta
}

// detailView renders the action-options for the selected recommendation
// (VAL-MENU-DETAIL-001). Choosing an action opens its placeholder text; every
// action is a mock this release — nothing is installed or changed.
func (m Model) detailView() string {
	if m.menuIdx < 0 || m.menuIdx >= len(m.snap.Catalog) {
		return dimStyle.Render("(no recommendation selected)")
	}
	e := m.snap.Catalog[m.menuIdx]

	var b strings.Builder
	b.WriteString(panelTitleStyle.Render(e.Title) + "\n")
	eff := m.effectiveFor(e)
	glyph, gStyle := recStatusDot(eff)
	b.WriteString(gStyle.Render(glyph) + " " + dimStyle.Render(recStatusWordFor(eff)+" · "+e.Category) + "\n")
	if e.Blurb != "" {
		b.WriteString(valueStyle.Render(e.Blurb) + "\n")
	}
	// The saved headline economics: effective ×, confidence, and the "why".
	b.WriteString(accentStyle.Render(fmt.Sprintf("×%s", fmtMult(e.EffectiveMult()))) +
		" " + dimStyle.Render("effective tokenomics multiplier (higher = better · baseline ×1) · confidence "+confidenceOr(e.Confidence)) + "\n")
	// The programmatic token-saving % that the multiplier implies (SavingsPercent),
	// plus the scope one-liner naming what the saving applies to.
	if s := e.SavingsPercent(); s > 0 {
		line := fmt.Sprintf("≈ %d%% token saving", s)
		if sc := strings.TrimSpace(e.Scope); sc != "" {
			line += " · " + sc
		}
		b.WriteString(okStyle.Render(line) + "\n")
	} else if sc := strings.TrimSpace(e.Scope); sc != "" {
		b.WriteString(dimStyle.Render(sc) + "\n")
	}
	if r := strings.TrimSpace(e.Rationale); r != "" {
		b.WriteString(dimStyle.Render("why: ") + valueStyle.Render(r) + "\n")
	}
	if f := strings.TrimSpace(e.Formula); f != "" {
		b.WriteString(dimStyle.Render("formula: "+f) + "\n")
	}
	// Actionable $-callout: what this method's multiplier is worth against the
	// user's own monthly spend (a snapshot-derived, clearly-caveated estimate — the
	// multiplier itself is a configurable estimate, not an asserted saving).
	if pot := potentialSavingsUSD(m.snap, e.EffectiveMult()); pot > 0 {
		b.WriteString(okStyle.Render("≈ "+fmtUSD(pot)+"/mo potential") + " " +
			dimStyle.Render("(est · ~"+fmtUSD(monthlySpendUSD(m.snap))+"/mo spend × this multiplier; speculative)") + "\n")
	}

	b.WriteString("\n" + labelStyle.Render("actions") + "\n")
	for i, a := range e.ActionOptions {
		cursor := "  "
		style := valueStyle
		if i == m.actionIdx {
			cursor = accentStyle.Render("▶ ")
			style = accentStyle
		}
		b.WriteString(cursor + style.Render(a) + "\n")
	}

	b.WriteString("\n" + warnStyle.Render("⚠ placeholder release — actions show mock text only; nothing is installed, enabled, or changed"))
	return b.String()
}

// actionView renders the chosen action's placeholder/mock markdown through
// Glamour (VAL-MENU-DETAIL-001). The text carries the recommendation's vision
// key points; the "Install, prep & enable" action additionally shows an explicit
// MOCK banner. No install/enable/system change is performed.
func (m Model) actionView() string {
	if m.menuIdx < 0 || m.menuIdx >= len(m.snap.Catalog) {
		return dimStyle.Render("(no recommendation selected)")
	}
	e := m.snap.Catalog[m.menuIdx]
	action := ""
	if m.actionIdx >= 0 && m.actionIdx < len(e.ActionOptions) {
		action = e.ActionOptions[m.actionIdx]
	}
	return RenderMarkdown(actionMarkdown(e, action))
}

// isInstallAction reports whether an action option is the (mocked) install/
// enable action, so its screen can carry an explicit no-install banner.
func isInstallAction(action string) bool {
	a := strings.ToLower(action)
	return strings.Contains(a, "install") || strings.Contains(a, "enable")
}

// actionMarkdown builds the placeholder markdown for a chosen action: a header,
// a clear mock/no-install notice, the recommendation's vision key points
// (Placeholder), and its multiplier estimates. It performs no side effects — it
// only produces text (VAL-MENU-DETAIL-001).
func actionMarkdown(e snapshot.CatalogEntry, action string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n\n", e.Title)
	if action != "" {
		fmt.Fprintf(&b, "**Action:** %s\n\n", action)
	}
	b.WriteString("_Placeholder / mock — no install, enable, prep, or system change is performed this release._\n\n")
	if isInstallAction(action) {
		b.WriteString("> **MOCK — Install, prep & enable.** In a later release this would set the recommendation up on your system. Nothing runs now; this is descriptive text only.\n\n")
	}
	b.WriteString("## Overview\n\n")
	body := e.Placeholder
	if strings.TrimSpace(body) == "" {
		body = e.Blurb
	}
	if strings.TrimSpace(body) == "" {
		body = "_(no description available)_"
	}
	b.WriteString(body + "\n\n")
	b.WriteString("## Estimated effect\n\n")
	fmt.Fprintf(&b, "- **effective tokenomics multiplier: ×%s** — tokens-per-dollar of value, higher is better, baseline ×1 (confidence %s)\n",
		fmtMult(e.EffectiveMult()), confidenceOr(e.Confidence))
	if f := strings.TrimSpace(e.Formula); f != "" {
		fmt.Fprintf(&b, "- formula: %s\n", f)
	}
	if r := strings.TrimSpace(e.Rationale); r != "" {
		fmt.Fprintf(&b, "- rationale: %s\n", r)
	}
	fmt.Fprintf(&b, "- token multiplier: ×%.2f · cost multiplier: ×%.2f (configurable estimates)\n", e.TokenMultiplier, e.CostMultiplier)
	return b.String()
}

// confidenceOr returns the confidence label or a dash placeholder when empty, so
// the detail/status surfaces always read cleanly.
func confidenceOr(c string) string {
	if strings.TrimSpace(c) == "" {
		return "—"
	}
	return c
}
