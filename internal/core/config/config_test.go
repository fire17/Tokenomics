package config

import (
	"math"
	"testing"
	"time"
)

func approx(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestDefaultLoads(t *testing.T) {
	c, err := Default()
	if err != nil {
		t.Fatalf("Default(): %v", err)
	}
	if c.SchemaVersion == "" {
		t.Error("empty schema_version")
	}
	if len(c.Models) == 0 {
		t.Fatal("no models in default config")
	}
	if c.Provenance.AccessDate.IsZero() {
		t.Error("provenance access_date not parsed")
	}
	if c.TokenizerRatio <= 1 {
		t.Errorf("tokenizer_ratio = %v, want > 1", c.TokenizerRatio)
	}
	for _, want := range []string{"cache_hit", "model_right_size", "context_hygiene", "batch", "plan_utilization"} {
		if _, ok := c.RatingWeights[want]; !ok {
			t.Errorf("rating weight %q missing", want)
		}
	}
}

// VAL-CONFIG-002: date-aware price lookup across the Sonnet-5 2026-09-01 boundary.
func TestDateAwarePricing_Sonnet5Boundary(t *testing.T) {
	c := MustDefault()

	before := time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC) // intro pricing
	after := time.Date(2026, 9, 15, 12, 0, 0, 0, time.UTC)  // post-boundary pricing
	boundary := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC) // exactly on boundary → new price

	pBefore, ok := c.PriceAt("claude-sonnet-5", before)
	if !ok {
		t.Fatal("no sonnet price before boundary")
	}
	pAfter, ok := c.PriceAt("claude-sonnet-5", after)
	if !ok {
		t.Fatal("no sonnet price after boundary")
	}
	pBoundary, _ := c.PriceAt("claude-sonnet-5", boundary)

	if !approx(pBefore.InputPerMTok, 2) || !approx(pBefore.OutputPerMTok, 10) {
		t.Errorf("before boundary = %v/%v, want 2/10", pBefore.InputPerMTok, pBefore.OutputPerMTok)
	}
	if !approx(pAfter.InputPerMTok, 3) || !approx(pAfter.OutputPerMTok, 15) {
		t.Errorf("after boundary = %v/%v, want 3/15", pAfter.InputPerMTok, pAfter.OutputPerMTok)
	}
	if !approx(pBoundary.InputPerMTok, 3) {
		t.Errorf("on boundary (2026-09-01) input = %v, want 3 (new price effective same day)", pBoundary.InputPerMTok)
	}

	// Cost of exactly 1M input tokens equals the per-MTok input price on each side.
	u := Usage{InputTokens: 1_000_000}
	costBefore, err := c.CostUSD("claude-sonnet-5", before, u, CostOptions{})
	if err != nil {
		t.Fatal(err)
	}
	costAfter, err := c.CostUSD("claude-sonnet-5", after, u, CostOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !approx(costBefore, 2.0) {
		t.Errorf("cost before = %v, want 2.0", costBefore)
	}
	if !approx(costAfter, 3.0) {
		t.Errorf("cost after = %v, want 3.0", costAfter)
	}
	if costBefore == costAfter {
		t.Error("date-aware cost did not change across the boundary")
	}
}

// VAL-CONFIG-001: cost logic reads the table — editing a model's price changes
// the computed cost for that model (no hardcoded price in the cost code).
func TestConfigDrivenCost_EditPriceChangesCost(t *testing.T) {
	c := MustDefault()
	at := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	u := Usage{InputTokens: 1_000_000, OutputTokens: 1_000_000}

	base, err := c.CostUSD("claude-opus-4-8", at, u, CostOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Opus 4.8 = 5/25 → 1M in + 1M out = $30.
	if !approx(base, 30.0) {
		t.Fatalf("base opus cost = %v, want 30.0", base)
	}

	// Edit the table: double the input price for opus.
	for i := range c.Models {
		if c.Models[i].Name == "claude-opus-4-8" {
			for j := range c.Models[i].Prices {
				c.Models[i].Prices[j].InputPerMTok *= 2 // 5 → 10
			}
		}
	}
	edited, err := c.CostUSD("claude-opus-4-8", at, u, CostOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// 1M in * 10 + 1M out * 25 = $35.
	if !approx(edited, 35.0) {
		t.Errorf("edited opus cost = %v, want 35.0", edited)
	}
	if edited == base {
		t.Error("editing the price table did not change the computed cost (price is hardcoded in logic?)")
	}
}

func TestModifiersApply(t *testing.T) {
	c := MustDefault()
	at := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)
	u := Usage{InputTokens: 1_000_000} // opus input = $5

	plain, _ := c.CostUSD("claude-opus-4-8", at, u, CostOptions{})
	batch, _ := c.CostUSD("claude-opus-4-8", at, u, CostOptions{Batch: true})
	fast, _ := c.CostUSD("claude-opus-4-8", at, u, CostOptions{FastMode: true})
	residency, _ := c.CostUSD("claude-opus-4-8", at, u, CostOptions{DataResidencyUS: true})

	if !approx(plain, 5.0) {
		t.Errorf("plain = %v, want 5.0", plain)
	}
	if !approx(batch, 2.5) {
		t.Errorf("batch (−50%%) = %v, want 2.5", batch)
	}
	if !approx(fast, 10.0) {
		t.Errorf("fast (×2) = %v, want 10.0", fast)
	}
	if !approx(residency, 5.5) {
		t.Errorf("residency (×1.1) = %v, want 5.5", residency)
	}
}

func TestUnknownModelErrors(t *testing.T) {
	c := MustDefault()
	if _, err := c.CostUSD("no-such-model", time.Now(), Usage{InputTokens: 1}, CostOptions{}); err == nil {
		t.Error("expected error for unknown model")
	}
}

func TestCreditsToUSD(t *testing.T) {
	c := MustDefault()
	if got := c.CreditsToUSD(100); !approx(got, 1.0) {
		t.Errorf("100 credits = $%v, want $1.0", got)
	}
}
