package engine

import (
	"context"
	"testing"
	"time"

	"tokenomics/internal/core/snapshot"
)

// VAL-ECON-002 / derived bottom line: a real assembly on a subsidized Max-20x
// plan (only plan-arbitrage active) populates NEXT-BEST-ACTION and WASTED-PCT
// live from the catalog + measured monthly spend, matching a hand-computed
// oracle — not placeholders.
//
// Present set = {plan-arbitrage ×40} → current multiplier 40. The strongest
// not-yet-active recommendation is auto-compaction (×3.67, the largest inactive
// EffectiveMultiplier), so the next-best projected multiplier is 40 × 3.67 =
// 146.8 and the monthly-$ gain is monthlyUSD × (1 − 40/146.8) = monthlyUSD ×
// (1 − 1/3.67). WASTED-PCT sits strictly between 0 and 100 (current 40 ≪ the
// achievable all-methods ceiling).
func TestAssemble_DerivedBottomLine_LiveValues(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	snap, err := Assemble(context.Background(), Options{
		ToolVersion:   "test",
		Now:           now,
		Provider:      stubUsageProvider{recs: claudeUsage(now, 10)},
		DetectSources: max20xSources(),
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}

	// Sanity: only plan-arbitrage is active in this scenario.
	present := map[string]bool{}
	for _, c := range snap.Catalog {
		present[c.ID] = c.Present
	}
	if !present["plan-arbitrage"] {
		t.Fatalf("expected plan-arbitrage active on a Max-20x plan; catalog=%+v", present)
	}

	nba := snap.NextBestAction
	if nba.RecKey != "auto-compaction" {
		t.Errorf("next-best rec_key = %q, want auto-compaction (highest inactive ×)", nba.RecKey)
	}
	if nba.RecName != "Auto-compaction / context hygiene" {
		t.Errorf("next-best rec_name = %q", nba.RecName)
	}
	if !approxEng(nba.ProjectedMultiplier, 40*3.67) {
		t.Errorf("projected multiplier = %v, want %v (40 × 3.67)", nba.ProjectedMultiplier, 40*3.67)
	}

	monthlyUSD := snap.Windows.Month.CostUSD
	if monthlyUSD <= 0 {
		t.Fatalf("monthly window cost = %v, want > 0 to price the gain", monthlyUSD)
	}
	wantGain := monthlyUSD * (1 - 40.0/(40*3.67))
	if !approxEng(nba.ProjectedMonthlyUSDGain, wantGain) {
		t.Errorf("projected monthly $ gain = %v, want %v (monthlyUSD %.4f × (1 − 40/146.8))", nba.ProjectedMonthlyUSDGain, wantGain, monthlyUSD)
	}
	// The gain is a fraction of monthly spend, never more than it.
	if nba.ProjectedMonthlyUSDGain > monthlyUSD {
		t.Errorf("gain %v exceeds monthly spend %v", nba.ProjectedMonthlyUSDGain, monthlyUSD)
	}

	if snap.WastedPct <= 0 || snap.WastedPct >= 100 {
		t.Errorf("wasted_pct = %v, want strictly within (0,100) with more headroom available", snap.WastedPct)
	}

	t.Logf("SAMPLE next_best_action: rec_key=%s rec_name=%q projected_multiplier=%.4f projected_monthly_usd_gain=%.4f (monthly_usd=%.4f)",
		nba.RecKey, nba.RecName, nba.ProjectedMultiplier, nba.ProjectedMonthlyUSDGain, monthlyUSD)
	t.Logf("SAMPLE wasted_pct=%.4f", snap.WastedPct)
}

// The multiplier metrics depend on the ACTIVE SET (presence), not on token
// volume; the $ gain scales with measured spend. So doubling usage leaves the
// projected multiplier and wasted-% unchanged while doubling the monthly-$ gain.
func TestAssemble_DerivedBottomLine_GainScalesWithSpend(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	assemble := func(scale int64) (mult, gain, wasted float64) {
		snap, err := Assemble(context.Background(), Options{
			Now:           now,
			Provider:      stubUsageProvider{recs: claudeUsage(now, scale)},
			DetectSources: max20xSources(),
		})
		if err != nil {
			t.Fatal(err)
		}
		return snap.NextBestAction.ProjectedMultiplier, snap.NextBestAction.ProjectedMonthlyUSDGain, snap.WastedPct
	}
	m1, g1, w1 := assemble(10)
	m2, g2, w2 := assemble(20)
	if !approxEng(m1, m2) || !approxEng(w1, w2) {
		t.Errorf("multiplier/wasted must not depend on volume: mult %v vs %v, wasted %v vs %v", m1, m2, w1, w2)
	}
	if !approxEng(g2, g1*2) {
		t.Errorf("doubling spend gave gain %v, want ~2× of %v", g2, g1)
	}
}

// Honest zero state: with no usage the multiplier collapses to the baseline
// everywhere, so there is no priced next-best action and nothing is "wasted".
func TestAssemble_DerivedBottomLine_NoUsageIsZero(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	snap, err := Assemble(context.Background(), Options{
		Now:           now,
		Provider:      emptyProvider{},
		DetectSources: max20xSources(),
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	if snap.NextBestAction != (snapshot.NextBestAction{}) {
		t.Errorf("next-best action = %+v, want zero value with no usage", snap.NextBestAction)
	}
	if snap.WastedPct != 0 {
		t.Errorf("wasted_pct = %v, want 0 with no usage", snap.WastedPct)
	}
}
