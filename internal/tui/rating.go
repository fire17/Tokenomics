package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/snapshot"
)

// ratingFactorInfo carries the human-friendly label and the one-line improvement
// lever for a rubric factor, keyed by the core component name. The scores and
// weights themselves come from the snapshot (Rating.Components) — this is only the
// presentation copy the drill-down wraps around them.
type ratingFactorInfo struct {
	label string
	lever string
}

// ratingFactors maps each core rubric component name to its display label and the
// single action that most improves it. Keys match economics.ratingOrder so every
// component the core emits resolves; an unknown key degrades to the raw name.
var ratingFactors = map[string]ratingFactorInfo{
	"cache_hit":        {"Cache hit rate", "keep prompts stable and avoid cache-busting edits so more input is served from cache"},
	"model_right_size": {"Model right-sizing", "route simpler turns to a cheaper model instead of the top-tier one"},
	"context_hygiene":  {"Context compaction", "compact/summarize context and enable auto-compaction to reuse more cache"},
	"batch":            {"Batch API usage", "run non-interactive/bulk jobs through the batch API for the batch discount"},
	"plan_utilization": {"Plan utilization", "put more of your subsidized plan's headroom to work before paying per-token"},
}

// factorInfoFor resolves a component's display info, degrading to the raw name and
// a generic lever when the name is unknown (e.g. a user-extended rubric).
func factorInfoFor(name string) ratingFactorInfo {
	if fi, ok := ratingFactors[name]; ok {
		return fi
	}
	return ratingFactorInfo{label: name, lever: "improve this factor to raise the rating"}
}

// biggestLever returns the component whose improvement would add the most to the
// overall score: the one maximizing weight × (100 − score) — the largest unearned
// contribution. ok is false when there are no components. This is the "single
// biggest lever" the drill-down highlights.
func biggestLever(cs []snapshot.RatingComponent) (snapshot.RatingComponent, bool) {
	best := snapshot.RatingComponent{}
	found := false
	var bestGap float64 = -1
	for _, c := range cs {
		gap := c.Weight * (100 - c.Score)
		if gap > bestGap {
			bestGap, best, found = gap, c, true
		}
	}
	return best, found
}

// ratingBar renders a compact 0–100 score as a fixed-width unicode meter so the
// per-factor scores are visually comparable at a glance.
func ratingBar(score float64, width int) string {
	if width < 1 {
		width = 1
	}
	filled := int(score/100*float64(width) + 0.5)
	if filled < 0 {
		filled = 0
	}
	if filled > width {
		filled = width
	}
	return okStyle.Render(strings.Repeat("█", filled)) + dimStyle.Render(strings.Repeat("░", width-filled))
}

// enterRating opens the rating rubric drill-down (VAL-RATING-DRILL-001).
func (m Model) enterRating() (Model, bool) {
	m.view = viewRating
	return m, true
}

// updateRating handles the rating drill-down: it is read-only, so any back key
// returns to the dashboard.
func (m Model) updateRating(msg tea.KeyPressMsg) (Model, bool) {
	switch msg.String() {
	case "esc", "b", "left", "h":
		m.view = viewDashboard
		return m, true
	}
	return m, false
}

// ratingDrillView renders the rating rubric drill-down: the overall grade/score,
// each of the five rubric factors with its weight, 0–100 score, and contribution
// to the total, and a callout naming the single biggest lever to improve. Every
// number is read from the snapshot's Rating.Components (the core breakdown); the
// view computes no economics. It degrades to the weight-only rubric when there is
// no usage yet (grade N/A, all scores 0).
func (m Model) ratingDrillView() string {
	r := m.snap.Rating
	var b strings.Builder

	b.WriteString(panelTitleStyle.Render("Rating rubric — where your score comes from") + "\n")

	grade := r.Grade
	if grade == "" {
		grade = "N/A"
	}
	if grade == "N/A" {
		b.WriteString(dimStyle.Render("no usage yet — showing the rubric weights only") + "\n\n")
	} else {
		b.WriteString(accentStyle.Render(fmt.Sprintf("%d/100", r.Score)) + " " +
			gradeStyle(grade).Render("("+grade+")") + "  " +
			dimStyle.Render("overall optimization rating") + "\n\n")
	}

	if len(r.Components) == 0 {
		b.WriteString(dimStyle.Render("(no rubric breakdown available)"))
		return panelBoxStyle.Render(b.String())
	}

	// Header row for the factor table.
	b.WriteString(dimStyle.Render(fmt.Sprintf("%-20s %-6s %-14s %-8s %s", "factor", "weight", "score", "of", "meter")) + "\n")
	for _, c := range r.Components {
		fi := factorInfoFor(c.Name)
		contribution := c.Weight / 100 * c.Score
		b.WriteString(fmt.Sprintf("%-20s %-6s %-14s %-8s %s\n",
			valueStyle.Render(fmt.Sprintf("%-20s", fi.label)),
			dimStyle.Render(fmt.Sprintf("%2.0f%%", c.Weight)),
			accentStyle.Render(fmt.Sprintf("%5.1f/100", c.Score)),
			dimStyle.Render(fmt.Sprintf("+%.1f", contribution)),
			ratingBar(c.Score, 12),
		))
	}

	if lever, ok := biggestLever(r.Components); ok {
		fi := factorInfoFor(lever.Name)
		b.WriteString("\n" + projTitleStyle.Render("Biggest lever: "+fi.label) + "\n")
		b.WriteString(dimStyle.Render("→ "+fi.lever) + "\n")
		b.WriteString(dimStyle.Render(fmt.Sprintf("(at %2.0f%% weight and only %.0f/100, this factor leaves the most points on the table)", lever.Weight, lever.Score)))
	}

	// #14 Path-to-Next-Grade Coach: the concrete move to reach the next grade, sharing
	// this panel's border (GradeCoachBlock is intentionally not self-boxed). Returns ""
	// for N/A/no-usage, so it appends cleanly.
	if coach := m.GradeCoachViewFor(); coach != "" {
		b.WriteString("\n\n" + coach)
	}

	return panelBoxStyle.Render(b.String())
}
