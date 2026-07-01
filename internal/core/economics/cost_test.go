package economics

import (
	"testing"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/registry"
)

// at is the fixed instant every cost golden is priced at: 2026-07-01, on the
// Opus/Haiku/Fable 2026-01-01 rows and the Sonnet intro (2026-02-01) row.
var at = time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC)

func claudeRec(model string, in, out, cacheRead, write5m int64) registry.UsageRecord {
	return registry.UsageRecord{
		Harness: "claude", Model: model, Timestamp: at,
		InputTokens: in, OutputTokens: out, CacheReadTokens: cacheRead,
		CacheCreation5mTokens: write5m, CacheCreationTokens: write5m,
		TotalTokens: in + out + cacheRead + write5m,
	}
}

// VAL-COST-001: hand-computed Claude cost, a multi-model case, and a modifier case.
func TestCostUSD_ClaudeGolden(t *testing.T) {
	cfg := config.MustDefault()

	// Single model (Opus 4.8 @ 5/25, cache-read 0.5, write-5m 6.25):
	//   1,000,000×5 + 500,000×25 + 200,000×0.5 + 100,000×6.25, all /1e6
	//   = 5 + 12.5 + 0.1 + 0.625 = 18.225
	opus := claudeRec("claude-opus-4-8", 1_000_000, 500_000, 200_000, 100_000)
	cost, ok := RecordCostUSD(cfg, opus, config.CostOptions{})
	if !ok || !approx(cost, 18.225) {
		t.Fatalf("opus record cost = %v (ok=%v), want 18.225", cost, ok)
	}

	// Multi-model: add Haiku 4.5 (1/5): 2,000,000×1 + 1,000,000×5 /1e6 = 7.0.
	haiku := claudeRec("claude-haiku-4-5", 2_000_000, 1_000_000, 0, 0)
	b := CostOfRecords(cfg, []registry.UsageRecord{opus, haiku}, config.CostOptions{})
	if !approx(b.TotalUSD, 25.225) {
		t.Errorf("multi-model total = %v, want 25.225", b.TotalUSD)
	}
	if !approx(b.ByModel["claude-opus-4-8"], 18.225) || !approx(b.ByModel["claude-haiku-4-5"], 7.0) {
		t.Errorf("per-model = %+v, want opus 18.225 / haiku 7.0", b.ByModel)
	}

	// Modifier: batch (−50%) halves the opus cost.
	batch, _ := RecordCostUSD(cfg, opus, config.CostOptions{Batch: true})
	if !approx(batch, 18.225/2) {
		t.Errorf("batch opus cost = %v, want %v", batch, 18.225/2)
	}
	if batch == cost {
		t.Error("batch modifier did not change the cost")
	}
}

// VAL-COST-002: Codex credit→USD, cross-provider total, and a modifier case.
func TestCostUSD_CodexAndCrossProvider(t *testing.T) {
	cfg := config.MustDefault()

	// gpt-5.5 is credit-priced (125/750 credits, cache-read 12.5), 100 credits = $1.
	// input 1,000,000 (200,000 cached), output 1,000,000:
	//   non-cached input 800,000×125 + output 1,000,000×750 + cached 200,000×12.5
	//   = 100 + 750 + 2.5 = 852.5 credits → $8.525
	codex := registry.UsageRecord{
		Harness: "codex", Model: "gpt-5.5", Timestamp: at,
		InputTokens: 1_000_000, OutputTokens: 1_000_000,
		CacheReadTokens: 200_000, ReasoningTokens: 300_000, TotalTokens: 2_000_000,
	}
	cost, ok := RecordCostUSD(cfg, codex, config.CostOptions{})
	if !ok || !approx(cost, 8.525) {
		t.Fatalf("codex record cost = %v (ok=%v), want 8.525 (credit→USD)", cost, ok)
	}
	// Sanity: pricing the same tokens with Claude Opus would be far higher —
	// proves Codex is NOT priced with Claude prices.
	if wrong, _ := RecordCostUSD(cfg, registry.UsageRecord{Harness: "claude", Model: "claude-opus-4-8", Timestamp: at, InputTokens: 800_000, OutputTokens: 1_000_000, CacheReadTokens: 200_000}, config.CostOptions{}); approx(wrong, cost) {
		t.Error("codex cost coincides with Claude-priced cost — credit table not applied")
	}

	// Cross-provider total = Claude (USD) + Codex (credit→USD).
	opus := claudeRec("claude-opus-4-8", 1_000_000, 500_000, 200_000, 100_000) // 18.225
	b := CostOfRecords(cfg, []registry.UsageRecord{opus, codex}, config.CostOptions{})
	if !approx(b.ByProvider["claude"], 18.225) || !approx(b.ByProvider["codex"], 8.525) {
		t.Errorf("by provider = %+v, want claude 18.225 / codex 8.525", b.ByProvider)
	}
	if !approx(b.TotalUSD, 18.225+8.525) {
		t.Errorf("cross-provider total = %v, want %v", b.TotalUSD, 18.225+8.525)
	}
	// The combined figure must equal the sum of per-provider costs exactly.
	if !approx(b.TotalUSD, b.ByProvider["claude"]+b.ByProvider["codex"]) {
		t.Error("total is not the sum of per-provider costs")
	}

	// Modifier on Codex: batch halves the credit→USD result.
	batch, _ := RecordCostUSD(cfg, codex, config.CostOptions{Batch: true})
	if !approx(batch, 8.525/2) {
		t.Errorf("batch codex cost = %v, want %v", batch, 8.525/2)
	}
}

// Unknown models degrade to unpriced (0, tracked) rather than failing the rollup.
// "gpt-4o" is deliberately absent from the price table (the current Codex/GPT
// rows are the gpt-5.x family), so it exercises the unpriced path.
func TestCostUSD_UnknownModelDegrades(t *testing.T) {
	cfg := config.MustDefault()
	recs := []registry.UsageRecord{
		claudeRec("claude-opus-4-8", 1_000_000, 0, 0, 0), // $5
		{Harness: "codex", Model: "gpt-4o", Timestamp: at, InputTokens: 1_000_000, TotalTokens: 1_000_000},
	}
	b := CostOfRecords(cfg, recs, config.CostOptions{})
	if !approx(b.TotalUSD, 5.0) {
		t.Errorf("total with one unpriced model = %v, want 5.0", b.TotalUSD)
	}
	if b.PricedCount != 1 || len(b.Unpriced) != 1 || b.Unpriced[0] != "gpt-4o" {
		t.Errorf("unpriced tracking = count %d / %v, want 1 priced, [gpt-4o]", b.PricedCount, b.Unpriced)
	}
}

// Task #18 (Codex pricing): the heavy real-usage Codex/GPT models must now price
// to nonzero USD (previously $0 because only gpt-5.5 had a price row). Proves
// every one of the added models is priced, with a hand-computed golden for the
// user's top model (gpt-5.3-codex), all via the credit→USD (100 credits = $1)
// path.
func TestCostUSD_CodexModelsPriced(t *testing.T) {
	cfg := config.MustDefault()

	// gpt-5.3-codex is credit-priced 43.75 in / 4.375 cached / 350 out.
	// input 1,000,000 (200,000 cached), output 1,000,000:
	//   non-cached input 800,000×43.75 + output 1,000,000×350 + cached 200,000×4.375
	//   = 35 + 350 + 0.875 = 385.875 credits → $3.85875 (÷100).
	rec := registry.UsageRecord{
		Harness: "codex", Model: "gpt-5.3-codex", Timestamp: at,
		InputTokens: 1_000_000, OutputTokens: 1_000_000,
		CacheReadTokens: 200_000, ReasoningTokens: 300_000, TotalTokens: 2_000_000,
	}
	cost, ok := RecordCostUSD(cfg, rec, config.CostOptions{})
	if !ok {
		t.Fatal("gpt-5.3-codex not priced — expected a price row")
	}
	if cost <= 0 {
		t.Fatalf("gpt-5.3-codex cost = %v, want nonzero USD", cost)
	}
	if !approx(cost, 3.85875) {
		t.Errorf("gpt-5.3-codex cost = %v, want 3.85875 (credit→USD)", cost)
	}

	// Every model from the user's heavy Codex usage must now be priced (nonzero,
	// not tracked as unpriced) — no more silent $0.
	models := []string{
		"gpt-5.4", "gpt-5.4-mini", "gpt-5.2-codex",
		"gpt-5.3-codex", "gpt-5.1-codex-mini", "gpt-5.2",
	}
	recs := make([]registry.UsageRecord, 0, len(models))
	for _, m := range models {
		recs = append(recs, registry.UsageRecord{
			Harness: "codex", Model: m, Timestamp: at,
			InputTokens: 1_000_000, OutputTokens: 1_000_000,
			CacheReadTokens: 200_000, TotalTokens: 2_000_000,
		})
	}
	b := CostOfRecords(cfg, recs, config.CostOptions{})
	if len(b.Unpriced) != 0 {
		t.Fatalf("unpriced Codex models = %v, want none", b.Unpriced)
	}
	if b.PricedCount != len(models) {
		t.Fatalf("priced count = %d, want %d", b.PricedCount, len(models))
	}
	for _, m := range models {
		if b.ByModel[m] <= 0 {
			t.Errorf("model %s cost = %v, want nonzero USD", m, b.ByModel[m])
		}
	}
	if b.ByProvider["codex"] <= 0 {
		t.Error("codex provider total is not positive")
	}
}
