package economics

import (
	"testing"

	"tokenomics/internal/core/data"
	"tokenomics/internal/core/registry"
)

// VAL-RANK-CORE-001: fixed multi-harness usage → the EXACT deterministic ranked
// order of models and of effort levels, including the lexicographic tiebreak.
func TestRankModelsAndEfforts(t *testing.T) {
	records := []registry.UsageRecord{
		{Harness: "claude", Model: "claude-opus-4-8", TotalTokens: 500},
		{Harness: "claude", Model: "claude-fable-5", TotalTokens: 300},   // ties haiku
		{Harness: "claude", Model: "claude-haiku-4-5", TotalTokens: 300}, // ties fable
		{Harness: "codex", Model: "gpt-5.5", Effort: "high", TotalTokens: 300},
		{Harness: "codex", Model: "gpt-5.5", Effort: "low", TotalTokens: 200},    // ties medium
		{Harness: "codex", Model: "gpt-5.5", Effort: "medium", TotalTokens: 200}, // ties low
	}
	agg := data.Summarize(records)

	// Models by aggregated cross-harness volume:
	//   gpt-5.5 = 300+200+200 = 700, opus 500, then the fable/haiku tie at 300
	//   broken alphabetically: "claude-fable-5" < "claude-haiku-4-5".
	models := RankModels(agg)
	wantModels := []Ranked{
		{Key: "gpt-5.5", TotalTokens: 700, Rank: 1},
		{Key: "claude-opus-4-8", TotalTokens: 500, Rank: 2},
		{Key: "claude-fable-5", TotalTokens: 300, Rank: 3},
		{Key: "claude-haiku-4-5", TotalTokens: 300, Rank: 4},
	}
	if len(models) != len(wantModels) {
		t.Fatalf("model rank len = %d, want %d (%+v)", len(models), len(wantModels), models)
	}
	for i, w := range wantModels {
		if models[i] != w {
			t.Errorf("model rank[%d] = %+v, want %+v", i, models[i], w)
		}
	}

	// Effort by aggregated volume: high 300, then the low/medium tie at 200
	// broken alphabetically: "low" < "medium".
	efforts := RankEfforts(agg)
	wantEfforts := []Ranked{
		{Key: "high", TotalTokens: 300, Rank: 1},
		{Key: "low", TotalTokens: 200, Rank: 2},
		{Key: "medium", TotalTokens: 200, Rank: 3},
	}
	if len(efforts) != len(wantEfforts) {
		t.Fatalf("effort rank len = %d, want %d (%+v)", len(efforts), len(wantEfforts), efforts)
	}
	for i, w := range wantEfforts {
		if efforts[i] != w {
			t.Errorf("effort rank[%d] = %+v, want %+v", i, efforts[i], w)
		}
	}
}
