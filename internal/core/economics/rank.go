package economics

import (
	"sort"

	"tokenomics/internal/core/data"
)

// Ranked is one entry in a deterministic ranking: its key (model name or effort
// level), the aggregated token volume it was ranked by, and its 1-based rank.
type Ranked struct {
	Key         string `json:"key"`
	TotalTokens int64  `json:"total_tokens"`
	Rank        int    `json:"rank"`
}

// rankBuckets ranks the keys of a per-category bucket map by aggregated
// TotalTokens, descending. The tiebreak is the key in ascending lexicographic
// order, so equal-volume entries have a fully specified, deterministic order and
// stable rank numbers regardless of map iteration order.
func rankBuckets(m map[string]data.Bucket) []Ranked {
	out := make([]Ranked, 0, len(m))
	for k, b := range m {
		out = append(out, Ranked{Key: k, TotalTokens: b.TotalTokens})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TotalTokens != out[j].TotalTokens {
			return out[i].TotalTokens > out[j].TotalTokens // higher volume first
		}
		return out[i].Key < out[j].Key // deterministic tiebreak
	})
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

// RankModels ranks models by aggregated cross-harness usage. data.Summarize
// already sums a model's tokens across every harness, so this is the oracle
// behind the questionnaire's "detected daily-driver" models (VAL-RANK-CORE-001).
func RankModels(agg data.Aggregate) []Ranked { return rankBuckets(agg.ByModel) }

// RankEfforts ranks reasoning-effort levels (e.g. low/medium/high) by aggregated
// cross-harness usage, with the same descending-volume / lexicographic-tiebreak
// order as RankModels.
func RankEfforts(agg data.Aggregate) []Ranked { return rankBuckets(agg.ByEffort) }
