package tui

// Ranked-for-You Recommendations (UX backlog #16).
//
// Instead of surfacing recommendations in their static catalog order, this
// feature reorders them by the DOLLARS of measured monthly waste each one
// targets on THIS machine, and annotates every row with that figure — e.g.
// "For you #1: auto-compaction — targets $48/mo". The ranking is derived
// entirely from the snapshot the core already produces (the compounding
// tokenomics multiplier scored over the active set, priced against measured
// monthly spend), so it reflects the machine's real leaks rather than a generic
// order. It computes no economics of its own: the marginal dollars a rec targets
// are scored through the SAME columnMultiplier / monthlySpendUSD seam the
// Projection and Compare views use (VAL-ECON-002), so the three surfaces can
// never disagree.
//
// The integrator wires this in as an OPTIONAL recommendation ordering: call
// RankForYou(snap) to get the reordered list (or RankForYouOrder for just the
// catalog-index permutation to reorder an existing menu), and RenderRankedForYou
// to draw the standalone panel. Nothing here mutates the snapshot or the Model.

import (
	"fmt"
	"sort"
	"strings"

	"charm.land/lipgloss/v2"

	"tokenomics/internal/core/snapshot"
)

// RankedRec is one recommendation ranked by the measured monthly waste it
// targets on this machine. It carries the original catalog entry, its position
// in the unranked catalog (so an integrator can map back), its 1-based rank in
// the reordered list, the marginal $/month it targets (see RankForYou), and
// whether it is already detected active (active recs target $0 more and sink to
// the bottom).
type RankedRec struct {
	Entry     snapshot.CatalogEntry
	Index     int     // original 0-based index in snap.Catalog
	Rank      int     // 1-based rank in the reordered list
	TargetUSD float64 // marginal projected $/mo this rec targets on top of the active set
	Active    bool    // already detected present/active
}

// RankForYou reorders the snapshot's recommendation catalog by the dollars of
// measured monthly waste each entry targets, most-impactful first.
//
// For every catalog entry the "targeted $" is the MARGINAL projected monthly
// saving from activating that one rec on top of the currently-active set:
// monthly_spend × (1 − current_multiplier ÷ multiplier_with_this_rec_added),
// scored through columnMultiplier (the shared compounding-economics seam). An
// already-active rec adds nothing marginal, so it targets $0 and sorts last.
// When there is no measured spend every target is $0 and the list degrades to a
// stable, honest fallback order (effective multiplier desc, then catalog order)
// rather than a fabricated ranking.
//
// The result is deterministic: ties on targeted $ break by effective multiplier
// (desc), then by original catalog index (asc). Recommendations are never
// dropped — the full catalog is returned, reordered. Returns an empty slice for
// an empty catalog.
func RankForYou(s snapshot.Snapshot) []RankedRec {
	if len(s.Catalog) == 0 {
		return nil
	}

	current := currentOnSet(s)
	curMult := columnMultiplier(s, current)
	monthly := monthlySpendUSD(s)

	out := make([]RankedRec, 0, len(s.Catalog))
	for i, e := range s.Catalog {
		rr := RankedRec{Entry: e, Index: i, Active: e.Present}
		if !e.Present && monthly > 0 {
			on := cloneOnSet(current)
			on[e.ID] = true
			projMult := columnMultiplier(s, on)
			if projMult > curMult {
				rr.TargetUSD = monthly * (1 - curMult/projMult)
			}
		}
		out = append(out, rr)
	}

	sort.SliceStable(out, func(a, b int) bool {
		ra, rb := out[a], out[b]
		if ra.TargetUSD != rb.TargetUSD {
			return ra.TargetUSD > rb.TargetUSD
		}
		if ma, mb := ra.Entry.EffectiveMult(), rb.Entry.EffectiveMult(); ma != mb {
			return ma > mb
		}
		return ra.Index < rb.Index
	})

	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

// RankForYouOrder returns just the permutation of catalog indices produced by
// RankForYou — the ranked order as 0-based indices into snap.Catalog. It is the
// minimal hook for an integrator who already renders the recommendation menu and
// only wants to reorder existing rows (e.g. behind a toggle) without adopting the
// RankedRec type or this file's renderer.
func RankForYouOrder(s snapshot.Snapshot) []int {
	ranked := RankForYou(s)
	order := make([]int, len(ranked))
	for i, r := range ranked {
		order[i] = r.Index
	}
	return order
}

// RenderRankedForYou draws the standalone "Ranked for You" panel: a title, then
// one line per recommendation in ranked order — "#N Title" with the dollars it
// targets annotated on the right. Rows that target real dollars are highlighted;
// zero-target rows (already active, or no measured spend) are dimmed with an
// explanatory tag so the panel is honest when there is nothing to rank. Returns
// "" for an empty catalog so the region is simply absent.
//
// width is the render width budget in cells (<=0 means "unconstrained"); the
// title, annotations and truncation adapt to it. This function reads only the
// snapshot and package styles, so an integrator can render it from any view.
func RenderRankedForYou(s snapshot.Snapshot, width int) string {
	ranked := RankForYou(s)
	if len(ranked) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(panelTitleStyle.Render("Ranked for You"))
	if hasTargets(ranked) {
		b.WriteString(dimStyle.Render("  · recommendations ordered by the $/mo they target on this machine"))
	} else {
		b.WriteString(dimStyle.Render("  · no measured spend yet — showing catalog order by leverage"))
	}
	b.WriteString("\n")

	for _, r := range ranked {
		b.WriteString(rankedRecLine(r, width))
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// rankedRecLine renders a single ranked recommendation row. Exposed as a helper
// so an integrator can compose rows into an existing menu layout instead of the
// whole panel.
func rankedRecLine(r RankedRec, width int) string {
	rankStr := fmt.Sprintf("#%d", r.Rank)
	rankTag := accentStyle.Render(rankStr)

	var ann string
	switch {
	case r.Active:
		ann = okStyle.Render("active") + dimStyle.Render(" · already captured")
	case r.TargetUSD > 0:
		ann = okStyle.Render("targets " + fmtUSD(r.TargetUSD) + "/mo")
	default:
		ann = dimStyle.Render("×" + fmtMult(r.Entry.EffectiveMult()) + " leverage")
	}

	title := r.Entry.Title
	full := rankTag + " " + valueStyle.Render(title) + dimStyle.Render(" — ") + ann
	if width <= 0 || lipgloss.Width(full) <= width {
		return full
	}

	// Too wide: drop the annotation, then truncate the title on its PLAIN text
	// (so ANSI styling is never cut mid-sequence) leaving room for the rank tag.
	// The rank tag stays legible even in a very narrow column.
	titleBudget := width - lipgloss.Width(rankStr) - 1
	if titleBudget < 1 {
		return rankTag
	}
	return rankTag + " " + valueStyle.Render(truncate(title, titleBudget))
}

// hasTargets reports whether any ranked rec targets real dollars — i.e. there is
// something meaningful to rank by (measured spend and unrealized leverage).
func hasTargets(ranked []RankedRec) bool {
	for _, r := range ranked {
		if r.TargetUSD > 0 {
			return true
		}
	}
	return false
}
