package tui

import (
	"fmt"
	"sort"
	"strings"

	"tokenomics/internal/core/snapshot"
)

// This file implements UX backlog item #2 — the First-Run Quick-Wins Triage
// Card. Immediately after the setup questionnaire, on the first dashboard, we
// show a one-screen card naming the top-3 cheapest-to-adopt (not-yet-active)
// recommendations with their per-rec projected $/mo, so a brand-new user gets
// concrete value before exploring anything.
//
// It computes NO new economics: per-rec $ is derived through the SAME compounding
// seam the Projection panel and NextBestAction use (columnMultiplier over
// {active} vs {active ∪ this rec}, priced against monthlySpendUSD). It only reads
// the snapshot and reuses existing package styles/helpers, so the integrator can
// drop it in with a single call.

// DefaultQuickWinCount is how many recommendations the triage card names.
const DefaultQuickWinCount = 3

// QuickWin is one row of the First-Run Quick-Wins card: a not-yet-active
// recommendation and its projected per-rec monthly $ gain (0 when there is no
// measured spend to price it against, i.e. an honest "unpriced" state).
type QuickWin struct {
	Entry      snapshot.CatalogEntry
	MonthlyUSD float64
}

// TopQuickWins returns up to n not-yet-active recommendations ranked "cheapest to
// adopt first" — by projected per-rec monthly $ gain (each scored as "activate
// this ONE rec on top of the current detected-active set"), highest first, ties
// broken by catalog order for stability. Already-active recs are excluded (they
// add nothing). When there is no measured spend every gain is 0 and the list
// falls back to catalog order, so a brand-new user still sees concrete rec names.
// n <= 0 uses DefaultQuickWinCount.
func TopQuickWins(s snapshot.Snapshot, n int) []QuickWin {
	if n <= 0 {
		n = DefaultQuickWinCount
	}
	cur := currentOnSet(s)
	curMult := columnMultiplier(s, cur)
	monthly := monthlySpendUSD(s)

	var wins []QuickWin
	for _, e := range s.Catalog {
		if e.Present {
			continue
		}
		wins = append(wins, QuickWin{
			Entry:      e,
			MonthlyUSD: quickWinUSD(s, cur, curMult, monthly, e),
		})
	}

	sort.SliceStable(wins, func(i, j int) bool {
		return wins[i].MonthlyUSD > wins[j].MonthlyUSD
	})
	if len(wins) > n {
		wins = wins[:n]
	}
	return wins
}

// quickWinUSD prices activating one recommendation on top of the current active
// set: monthly × (1 − curMult ÷ projMult). It reuses the compounding seam
// (columnMultiplier) rather than each rec's raw multiplier so overlap/interaction
// with the already-active set is honored exactly as the Projection panel does.
// Returns 0 when there is no spend or the rec adds no leverage.
func quickWinUSD(s snapshot.Snapshot, cur map[string]bool, curMult, monthly float64, e snapshot.CatalogEntry) float64 {
	if monthly <= 0 {
		return 0
	}
	with := cloneOnSet(cur)
	with[e.ID] = true
	projMult := columnMultiplier(s, with)
	if projMult <= curMult {
		return 0
	}
	return monthly * (1 - curMult/projMult)
}

// HasQuickWins reports whether the snapshot has at least one not-yet-active
// recommendation to surface — the integrator's gate for whether the card is worth
// showing at all (an all-optimized user has nothing to triage).
func HasQuickWins(s snapshot.Snapshot) bool {
	for _, e := range s.Catalog {
		if !e.Present {
			return true
		}
	}
	return false
}

// FirstRunCardView renders the one-screen First-Run Quick-Wins triage card for
// the given snapshot at the given render width: a bordered panel naming the top-3
// cheapest-to-adopt recs, each with its projected per-rec $/mo and tokenomics ×,
// plus a one-line "press any key to explore" dismiss hint. Returns "" when there
// is nothing to triage, so the integrator can treat "" as "show the normal
// dashboard instead". width <= 0 renders unconstrained.
func FirstRunCardView(s snapshot.Snapshot, width int) string {
	wins := TopQuickWins(s, DefaultQuickWinCount)
	if len(wins) == 0 {
		return ""
	}

	title := fmt.Sprintf("Quick Wins — top %d cheapest to adopt", len(wins))

	// Width of the widest rec name, so the $ column aligns.
	nameW := 0
	for _, w := range wins {
		if n := len([]rune(recLabel(w.Entry))); n > nameW {
			nameW = n
		}
	}

	var b strings.Builder
	b.WriteString(dimStyle.Render("A few concrete wins to start with — priced against your recent spend.") + "\n\n")

	for i, w := range wins {
		rank := accentStyle.Render(fmt.Sprintf("%d.", i+1))
		name := valueStyle.Render(padRight(recLabel(w.Entry), nameW))

		var usd string
		if w.MonthlyUSD > 0 {
			usd = okStyle.Render("+" + fmtUSD(w.MonthlyUSD) + "/mo")
		} else {
			usd = dimStyle.Render("$— /mo (no spend yet to price)")
		}

		mult := dimStyle.Render("×" + fmtMult(w.Entry.EffectiveMult()))

		b.WriteString(fmt.Sprintf("%s %s  %s  %s\n", rank, name, usd, mult))
	}

	b.WriteString("\n" + dimStyle.Render("These are your fastest levers. Press any key to explore the dashboard."))

	card := panel(title, b.String())
	if width > 0 {
		card = fitCardWidth(card, width)
	}
	return card
}

// FirstRunCardView is the Model-level convenience wrapper the integrator can call
// from View while the first-run card is active: it renders the card at the
// model's current width. Kept trivially thin so all logic stays in the pure,
// testable snapshot-level function above.
func (m Model) FirstRunCardView() string {
	return FirstRunCardView(m.snap, m.width)
}

// recLabel is the display name for a rec row: its Title, falling back to the
// catalog ID so a row is never blank.
func recLabel(e snapshot.CatalogEntry) string {
	if strings.TrimSpace(e.Title) != "" {
		return e.Title
	}
	return e.ID
}

// padRight pads s with spaces to at least w runes (never truncates).
func padRight(s string, w int) string {
	n := len([]rune(s))
	if n >= w {
		return s
	}
	return s + strings.Repeat(" ", w-n)
}

// fitCardWidth is a no-op passthrough placeholder for width-fitting: the bordered
// panel already lays out compactly, and lipgloss handles terminal downsampling,
// so we return the card unchanged rather than force a hard wrap that could break
// ANSI styling. It exists so the width parameter has a single, obvious clamp
// point if a future integrator needs to hard-cap the card.
func fitCardWidth(card string, width int) string {
	_ = width
	return card
}
