package tui

import (
	"fmt"
	"sort"
	"strings"

	"tokenomics/internal/core/economics"
	"tokenomics/internal/core/snapshot"
)

// UX backlog #14 — Path-to-Next-Grade Coach.
//
// Reads the already-computed weighted rating rubric (snapshot.Rating) and names
// the single cheapest move to the next letter grade — e.g.
//
//	B (82) → A: lift Cache hit rate 40→62 (+22 pts to factor, +6.6 to score) — cheapest jump available.
//
// It computes no economics: it consumes the core's Rating.Components (weight +
// 0–100 score per factor) and the A–F thresholds, and works out which single
// factor, lifted the least in its own score, would carry the overall score over
// the next grade line. This complements the rating drill-down (ratingDrillView
// in rating.go), which explains the score but not the cheapest way up.

// GradeCoachMove describes the single cheapest factor lift that moves the rating
// toward the next grade.
type GradeCoachMove struct {
	// Component is the rubric factor to improve (copied from the snapshot).
	Component snapshot.RatingComponent
	// FactorLabel / Lever are the human-friendly copy for the factor, reused from
	// the rating drill-down's ratingFactors table.
	FactorLabel string
	Lever       string
	// RequiredLift is how many points this factor's own 0–100 score must rise.
	RequiredLift float64
	// TargetFactorScore is Component.Score + RequiredLift (clamped to 100).
	TargetFactorScore float64
	// ScoreGain is the overall-rating points this lift adds
	// (Component.Weight/100 * RequiredLift).
	ScoreGain float64
	// Sufficient is true when this single move alone crosses the next-grade line.
	// When false, no single factor can reach the next grade on its own and this
	// is merely the highest-leverage first step.
	Sufficient bool
}

// GradeCoachPlan is the full result of the coach for a given rating.
type GradeCoachPlan struct {
	// HasNext is false when there is no higher grade to reach (already top grade)
	// or when there is no rubric/usage to reason about.
	HasNext bool
	// CurrentGrade / CurrentScore mirror the snapshot's headline rating.
	CurrentGrade string
	CurrentScore float64
	// NextGrade / NextThreshold are the grade immediately above and the score
	// floor required to reach it.
	NextGrade     string
	NextThreshold float64
	// PointsNeeded is NextThreshold - CurrentScore (points of overall score still
	// required to cross the line).
	PointsNeeded float64
	// Move is the recommended single cheapest lift. Only valid when HasNext.
	Move GradeCoachMove
	// HasMove is false when HasNext but no factor has any headroom to improve.
	HasMove bool
}

// nextGrade returns the letter and score floor of the grade immediately above
// score, using the A–F threshold table. ok is false when score already meets or
// exceeds the top (A) threshold. A nil/empty thresholds map falls back to
// economics.DefaultThresholds so callers need not thread config through.
func nextGrade(score float64, thresholds map[string]float64) (grade string, floor float64, ok bool) {
	t := thresholds
	if len(t) == 0 {
		t = economics.DefaultThresholds
	}
	type gr struct {
		letter string
		floor  float64
	}
	grs := make([]gr, 0, len(t))
	for letter, f := range t {
		grs = append(grs, gr{letter, f})
	}
	// Ascending by floor, so the first floor strictly above score is the next
	// grade up.
	sort.Slice(grs, func(i, j int) bool { return grs[i].floor < grs[j].floor })
	for _, g := range grs {
		if score < g.floor {
			return g.letter, g.floor, true
		}
	}
	return "", 0, false
}

// ComputeGradeCoach works out the cheapest single move to the next grade from a
// rating. thresholds may be nil to use economics.DefaultThresholds.
//
// "Cheapest" is measured as the smallest lift in a factor's own 0–100 score that
// carries the overall rating over the next-grade line. A factor with weight w
// contributes w/100 points of overall score per point of its own score, so the
// lift it needs is pointsNeeded / (w/100). Among factors with enough headroom to
// reach the line alone, the one needing the smallest lift wins. If no single
// factor can reach the line, the coach falls back to the factor that would add
// the most overall points (marking the move as not, by itself, sufficient).
func ComputeGradeCoach(r snapshot.Rating, thresholds map[string]float64) GradeCoachPlan {
	score := float64(r.Score)
	grade := r.Grade
	plan := GradeCoachPlan{CurrentGrade: grade, CurrentScore: score}

	// No rubric or no usage yet → nothing to coach.
	if len(r.Components) == 0 || grade == "" || grade == "N/A" {
		return plan
	}

	ng, floor, ok := nextGrade(score, thresholds)
	if !ok {
		return plan
	}
	plan.HasNext = true
	plan.NextGrade = ng
	plan.NextThreshold = floor
	plan.PointsNeeded = floor - score
	if plan.PointsNeeded < 0 {
		plan.PointsNeeded = 0
	}

	// Find the cheapest sufficient move; else the highest-leverage partial one.
	var best GradeCoachMove
	haveSufficient := false
	haveAny := false
	var bestFallbackGain float64 = -1

	for _, c := range r.Components {
		headroom := 100 - c.Score
		if c.Weight <= 0 || headroom <= 0 {
			continue // no lever here
		}
		fi := factorInfoFor(c.Name)
		perPoint := c.Weight / 100 // overall points per 1 point of factor lift
		maxGain := perPoint * headroom
		requiredLift := plan.PointsNeeded / perPoint

		if requiredLift <= headroom {
			// This factor alone can cross the line.
			move := GradeCoachMove{
				Component:         c,
				FactorLabel:       fi.label,
				Lever:             fi.lever,
				RequiredLift:      requiredLift,
				TargetFactorScore: c.Score + requiredLift,
				ScoreGain:         plan.PointsNeeded,
				Sufficient:        true,
			}
			// Cheapest = smallest lift in the factor's own score.
			if !haveSufficient || requiredLift < best.RequiredLift {
				best = move
				haveSufficient = true
				haveAny = true
			}
			continue
		}

		if !haveSufficient && maxGain > bestFallbackGain {
			bestFallbackGain = maxGain
			best = GradeCoachMove{
				Component:         c,
				FactorLabel:       fi.label,
				Lever:             fi.lever,
				RequiredLift:      headroom,
				TargetFactorScore: 100,
				ScoreGain:         maxGain,
				Sufficient:        false,
			}
			haveAny = true
		}
	}

	if haveAny {
		plan.Move = best
		plan.HasMove = true
	}
	return plan
}

// GradeCoachHeadline is a compact one-line summary of the plan, suitable for the
// rating view or a status strip — e.g.
//
//	B (82) → A: lift Cache hit rate 40→62 (+6.6 pts) — cheapest jump available.
//
// It returns "" when there is nothing actionable (already top grade, or no
// usage/rubric yet), so callers can conditionally render it.
func GradeCoachHeadline(plan GradeCoachPlan) string {
	if !plan.HasNext || !plan.HasMove {
		return ""
	}
	m := plan.Move
	tail := "cheapest jump available"
	if !m.Sufficient {
		tail = "biggest single step (more needed to reach " + plan.NextGrade + ")"
	}
	return fmt.Sprintf("%s (%.0f) → %s: lift %s %.0f→%.0f (+%.1f pts) — %s.",
		plan.CurrentGrade, plan.CurrentScore, plan.NextGrade,
		m.FactorLabel, m.Component.Score, m.TargetFactorScore, m.ScoreGain, tail)
}

// GradeCoachBlock renders the coach as a small multi-line, styled block matching
// the rating drill-down's look (title + arrow + how-to line). It returns "" when
// there is nothing actionable, so the integrator can append it to the rating
// view only when it has something to say.
//
// This does NOT wrap itself in a panel box — the integrator should place it
// inside the existing rating panel (e.g. appended to ratingDrillView's body,
// under the "Biggest lever" callout) so it shares one border.
func GradeCoachBlock(plan GradeCoachPlan) string {
	if !plan.HasNext {
		// Already at the top grade — a small, positive note (only when we know
		// there is a real rating to speak to).
		if plan.CurrentGrade != "" && plan.CurrentGrade != "N/A" {
			return okStyle.Render("Top grade reached — hold the line to keep your " + plan.CurrentGrade + ".")
		}
		return ""
	}
	if !plan.HasMove {
		return dimStyle.Render(fmt.Sprintf("Next grade %s needs +%.1f pts, but no factor has headroom to lift.",
			plan.NextGrade, plan.PointsNeeded))
	}

	m := plan.Move
	var b strings.Builder
	title := fmt.Sprintf("Path to %s: %s (%.0f) → %s needs +%.1f pts",
		plan.NextGrade, plan.CurrentGrade, plan.CurrentScore, plan.NextGrade, plan.PointsNeeded)
	b.WriteString(projTitleStyle.Render(title) + "\n")

	verb := "Cheapest jump"
	if !m.Sufficient {
		verb = "Biggest single step"
	}
	b.WriteString(accentStyle.Render(verb+": ") +
		valueStyle.Render(m.FactorLabel) + " " +
		accentStyle.Render(fmt.Sprintf("%.0f→%.0f", m.Component.Score, m.TargetFactorScore)) + " " +
		okStyle.Render(fmt.Sprintf("(+%.1f pts)", m.ScoreGain)) + "\n")

	b.WriteString(dimStyle.Render("→ "+m.Lever) + "\n")

	if m.Sufficient {
		b.WriteString(dimStyle.Render(fmt.Sprintf(
			"(at %.0f%% weight, lifting this one factor %.0f pts alone carries you to %s)",
			m.Component.Weight, m.RequiredLift, plan.NextGrade,
		)))
	} else {
		b.WriteString(warnStyle.Render(fmt.Sprintf(
			"(maxing this factor adds only +%.1f pts — you'll need gains elsewhere too to reach %s)",
			m.ScoreGain, plan.NextGrade,
		)))
	}
	return b.String()
}

// GradeCoachViewFor is the one-call convenience the integrator wires into the
// rating view: it takes the model's snapshot rating and renders the styled block
// (using DefaultThresholds). Returns "" when there is nothing to show.
func (m Model) GradeCoachViewFor() string {
	return GradeCoachBlock(ComputeGradeCoach(m.snap.Rating, nil))
}
