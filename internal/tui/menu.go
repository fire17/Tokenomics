package tui

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/snapshot"
)

// entryStatus is a menu row's detection state, driving both the label and the
// styling. It is derived entirely from the snapshot (Present + the method rule
// results), so green is detection-DRIVEN and never hardcoded
// (VAL-MENU-GREEN-001).
type entryStatus int

const (
	statusActive   entryStatus = iota // detected present → green
	statusNA                          // method whose input is undetectable → NA
	statusInactive                    // method detected but off/not applicable
	statusAbsent                      // tool not installed
)

// menuStatus resolves a catalog entry's status from the snapshot. Present always
// wins (green). For a method that is not present, the method rule's confidence
// distinguishes "NA" (undetectable) from "inactive" (detectably off) so a method
// item is never falsely green and correctly shows active/NA (VAL-MENU-GREEN-001).
func (m Model) menuStatus(e snapshot.CatalogEntry) entryStatus {
	if e.Present {
		return statusActive
	}
	if e.Category == "method" {
		for _, md := range m.snap.Detection.Methods {
			if md.ID != e.ID {
				continue
			}
			switch md.Confidence {
			case "na", "unknown", "":
				return statusNA
			default:
				return statusInactive
			}
		}
		return statusNA // a method with no rule result yet is NA, not a false green
	}
	return statusAbsent
}

// statusMark returns the presence glyph and its style for a status.
func statusMark(s entryStatus) (string, lipgloss.Style) {
	switch s {
	case statusActive:
		return "●", okStyle
	case statusNA:
		return "◌", dimStyle
	case statusInactive:
		return "○", warnStyle
	default:
		return "○", dimStyle
	}
}

// statusWord returns the human label for a status.
func statusWord(s entryStatus) string {
	switch s {
	case statusActive:
		return "active"
	case statusNA:
		return "NA"
	case statusInactive:
		return "inactive"
	default:
		return "not present"
	}
}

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
	var b strings.Builder
	b.WriteString(panelTitleStyle.Render("Recommendations — biggest savings first") + "\n")
	b.WriteString(dimStyle.Render("green ● = detected/active on this machine · enter to open") + "\n")

	if len(m.snap.Catalog) == 0 {
		b.WriteString("\n  " + dimStyle.Render("(catalog empty)"))
		return b.String()
	}

	lastCat := ""
	for i, e := range m.snap.Catalog {
		if e.Category != lastCat {
			b.WriteString("\n" + labelStyle.Render(categoryTitle(e.Category)) + "\n")
			lastCat = e.Category
		}
		b.WriteString(m.menuRow(i, e) + "\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// menuRow renders one catalog row: cursor, presence mark, title, status word,
// and the token multiplier. The title is green when the item is active.
func (m Model) menuRow(i int, e snapshot.CatalogEntry) string {
	st := m.menuStatus(e)
	glyph, gStyle := statusMark(st)

	cursor := "  "
	if i == m.menuIdx {
		cursor = accentStyle.Render("▶ ")
	}

	titleStyle := valueStyle
	if st == statusActive {
		titleStyle = okStyle // detected → green title
	}

	// Multi-select marker (space toggles it), in the distinct projection hue — a
	// state SEPARATE from the detection glyph so "selected to add" reads apart from
	// "active on this machine".
	selBox := dimStyle.Render("[ ]")
	if m.selected[e.ID] {
		selBox = projSelStyle.Render("[x]")
	}

	// Style the plain-padded title so the trailing multiplier column lines up
	// regardless of ANSI byte count (padding on a styled string would break). The
	// status WORD ("active"/"not present") is intentionally dropped (#43): the
	// presence dot's glyph + color already convey status, so the row stays clean and
	// only carries the EFFECTIVE tokenomics × (the headline figure).
	title := titleStyle.Render(fmt.Sprintf("%-44s", e.Title))
	meta := dimStyle.Render("· ×" + fmtMult(e.EffectiveMult()))
	return cursor + gStyle.Render(glyph) + " " + selBox + " " + title + "  " + meta
}

// detailView renders the action-options for the selected recommendation
// (VAL-MENU-DETAIL-001). Choosing an action opens its placeholder text; every
// action is a mock this release — nothing is installed or changed.
func (m Model) detailView() string {
	if m.menuIdx < 0 || m.menuIdx >= len(m.snap.Catalog) {
		return dimStyle.Render("(no recommendation selected)")
	}
	e := m.snap.Catalog[m.menuIdx]
	st := m.menuStatus(e)

	var b strings.Builder
	b.WriteString(panelTitleStyle.Render(e.Title) + "\n")
	glyph, gStyle := statusMark(st)
	b.WriteString(gStyle.Render(glyph) + " " + dimStyle.Render(statusWord(st)+" · "+e.Category) + "\n")
	if e.Blurb != "" {
		b.WriteString(valueStyle.Render(e.Blurb) + "\n")
	}
	// The saved headline economics: effective ×, confidence, and the "why".
	b.WriteString(accentStyle.Render(fmt.Sprintf("×%s", fmtMult(e.EffectiveMult()))) +
		" " + dimStyle.Render("effective tokenomics multiplier (higher = better · baseline ×1) · confidence "+confidenceOr(e.Confidence)) + "\n")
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
