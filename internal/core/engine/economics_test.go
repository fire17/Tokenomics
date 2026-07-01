package engine

import (
	"context"
	"testing"
	"time"

	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/registry"
)

// max20xSources is a detection stub that reports the Claude account as a
// subsidized Max-20x plan so the plan-subsidy multiplier has a plan cost to
// divide by; everything else is absent/unknown.
func max20xSources() *detect.Sources {
	s := stubDetectSources()
	s.Account = func() (detect.Account, bool) {
		return detect.Account{OrganizationRateLimitTier: "default_claude_max_20x"}, true
	}
	return s
}

// claudeUsage builds a Claude Opus record set with cache reads and cache
// creation so cache and compaction savings are non-zero.
func claudeUsage(now time.Time, scale int64) []registry.UsageRecord {
	return []registry.UsageRecord{{
		Harness: "claude", Model: "claude-opus-4-8", Timestamp: now.Add(-1 * time.Hour),
		InputTokens: 1_000_000 * scale, OutputTokens: 1_000_000 * scale,
		CacheReadTokens: 500_000 * scale, CacheCreationTokens: 200_000 * scale,
		CacheCreation5mTokens: 200_000 * scale,
		TotalTokens:           2_700_000 * scale,
	}}
}

// VAL-CLAIMS-001 + self-check: a real assembly with usage populates live savings
// (cache $, plan-subsidy multiplier) and a real rating grade — not placeholders.
func TestAssemble_PopulatesLiveSavingsAndRating(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	snap, err := Assemble(context.Background(), Options{
		ToolVersion:   "test",
		Now:           now,
		Provider:      stubUsageProvider{recs: claudeUsage(now, 1)},
		DetectSources: max20xSources(),
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}

	if snap.Savings.CacheUSD <= 0 {
		t.Errorf("cache savings = %v, want > 0 (measured from cache reads)", snap.Savings.CacheUSD)
	}
	if snap.Savings.PlanSubsidyMultiplier <= 0 {
		t.Errorf("plan-subsidy multiplier = %v, want > 0 (computed live)", snap.Savings.PlanSubsidyMultiplier)
	}
	if snap.Savings.CompactionUSD <= 0 {
		t.Errorf("compaction savings = %v, want > 0", snap.Savings.CompactionUSD)
	}
	if len(snap.Savings.Estimates) == 0 {
		t.Error("estimate figures should be flagged in Savings.Estimates (caveat model)")
	}
	if snap.Rating.Grade == "N/A" || snap.Rating.Grade == "" {
		t.Errorf("rating grade = %q, want a real letter grade with usage present", snap.Rating.Grade)
	}
	if snap.Rating.Score <= 0 {
		t.Errorf("rating score = %d, want > 0", snap.Rating.Score)
	}
	// Per-harness / per-window cost is now live (not stuck at 0).
	if snap.Windows.Total.CostUSD <= 0 {
		t.Errorf("total window cost = %v, want > 0", snap.Windows.Total.CostUSD)
	}
}

// VAL-CLAIMS-001: the plan-subsidy multiplier is COMPUTED, not hardcoded —
// doubling the usage doubles the list-price value and thus the multiplier.
func TestAssemble_PlanMultiplierRespondsToUsage(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	assemble := func(scale int64) float64 {
		snap, err := Assemble(context.Background(), Options{
			Now:           now,
			Provider:      stubUsageProvider{recs: claudeUsage(now, scale)},
			DetectSources: max20xSources(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return snap.Savings.PlanSubsidyMultiplier
	}
	single := assemble(1)
	double := assemble(2)
	if single <= 0 || double <= 0 {
		t.Fatalf("multipliers must be positive: %v / %v", single, double)
	}
	if !approxEng(double, single*2) {
		t.Errorf("doubling usage gave %v, want ~2× of %v (multiplier must respond to inputs)", double, single)
	}
}

func approxEng(a, b float64) bool {
	d := a - b
	if d < 0 {
		d = -d
	}
	return d < 1e-6
}
