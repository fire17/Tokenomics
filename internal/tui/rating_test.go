package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"tokenomics/internal/core/snapshot"
)

// VAL-RATING-DRILL-001: 'r' from the dashboard opens the rating rubric
// drill-down, which shows every rubric factor with its weight and per-factor
// score, and esc/b returns to the dashboard.
func TestRatingDrill_OpenAndReturn(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 45

	opened := mustModel(m.Update(key('r')))
	if opened.view != viewRating {
		t.Fatalf("'r' should open the rating drill-down, view=%d", opened.view)
	}

	frame := plain(opened.View().Content)
	for _, want := range []string{
		"Rating rubric", "Cache hit rate", "Model right-sizing",
		"Context compaction", "Batch API usage", "Plan utilization",
		"weight", "60.0/100", // cache_hit score from the fixture
	} {
		if !strings.Contains(frame, want) {
			t.Errorf("rating drill-down missing %q in:\n%s", want, frame)
		}
	}

	back := mustModel(opened.Update(tea.KeyPressMsg{Code: tea.KeyEscape}))
	if back.view != viewDashboard {
		t.Errorf("esc should return to the dashboard, view=%d", back.view)
	}
}

// VAL-RATING-DRILL-001: the drill-down names the single biggest lever — the
// factor with the largest weight×(100−score) unearned contribution. For the
// fixture that is batch (weight 15, score 0 → 1500, the max).
func TestRatingDrill_BiggestLever(t *testing.T) {
	m := NewModel(fixtureSnapshot(), true)
	m.width, m.height = 140, 45
	m.view = viewRating

	frame := plain(m.View().Content)
	if !strings.Contains(frame, "Biggest lever: Batch API usage") {
		t.Errorf("expected batch to be the biggest lever, got:\n%s", frame)
	}
}

// biggestLever picks the maximum weight×(100−score); ties resolve to the first.
func TestBiggestLever_PicksMaxUnearned(t *testing.T) {
	cs := []snapshot.RatingComponent{
		{Name: "cache_hit", Weight: 30, Score: 90},        // 30×10 = 300
		{Name: "plan_utilization", Weight: 15, Score: 10}, // 15×90 = 1350
		{Name: "batch", Weight: 15, Score: 100},           // 15×0  = 0
	}
	got, ok := biggestLever(cs)
	if !ok || got.Name != "plan_utilization" {
		t.Errorf("biggestLever = %+v ok=%v, want plan_utilization", got, ok)
	}
	if _, ok := biggestLever(nil); ok {
		t.Error("biggestLever(nil) should report ok=false")
	}
}

// VAL-RATING-DRILL-001: with no usage (grade N/A) the drill-down degrades to the
// weight-only rubric without crashing or showing garbage.
func TestRatingDrill_NAGraceful(t *testing.T) {
	s := fixtureSnapshot()
	s.Rating = snapshot.Rating{Score: 0, Grade: "N/A", TokenomicsMultiplier: 1.0, Components: []snapshot.RatingComponent{
		{Name: "cache_hit", Weight: 30, Score: 0},
		{Name: "batch", Weight: 15, Score: 0},
	}}
	m := NewModel(s, true)
	m.width, m.height = 140, 45
	m.view = viewRating

	frame := plain(m.View().Content)
	if !strings.Contains(frame, "rubric weights only") {
		t.Errorf("N/A drill-down should note weight-only mode, got:\n%s", frame)
	}
	if strings.Contains(frame, "NaN") || strings.Contains(frame, "Inf") {
		t.Errorf("N/A drill-down produced NaN/Inf:\n%s", frame)
	}
}
