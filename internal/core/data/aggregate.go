package data

import (
	"sort"

	"tokenomics/internal/core/registry"
)

// Bucket is a per-category token tally plus a record count. Category semantics
// follow registry.UsageRecord (disjoint for Claude; cached/reasoning are
// subsets for Codex — use TotalTokens for the honest total).
type Bucket struct {
	Records               int   `json:"records"`
	InputTokens           int64 `json:"input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	CacheReadTokens       int64 `json:"cache_read_tokens"`
	CacheCreationTokens   int64 `json:"cache_creation_tokens"`
	CacheCreation5mTokens int64 `json:"cache_creation_5m_tokens"`
	CacheCreation1hTokens int64 `json:"cache_creation_1h_tokens"`
	ReasoningTokens       int64 `json:"reasoning_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

// Add folds one record into the bucket.
func (b *Bucket) Add(r registry.UsageRecord) {
	b.Records++
	b.InputTokens += r.InputTokens
	b.OutputTokens += r.OutputTokens
	b.CacheReadTokens += r.CacheReadTokens
	b.CacheCreationTokens += r.CacheCreationTokens
	b.CacheCreation5mTokens += r.CacheCreation5mTokens
	b.CacheCreation1hTokens += r.CacheCreation1hTokens
	b.ReasoningTokens += r.ReasoningTokens
	b.TotalTokens += r.TotalTokens
}

// Aggregate is a categorized rollup of a record set: grand total plus
// breakdowns by harness, model, effort, service tier, and speed, and the
// sidechain subset. It is the "aggregates" half of the DataProvider handoff.
type Aggregate struct {
	Total         Bucket            `json:"total"`
	Sidechain     Bucket            `json:"sidechain"`
	ByHarness     map[string]Bucket `json:"by_harness"`
	ByModel       map[string]Bucket `json:"by_model"`
	ByEffort      map[string]Bucket `json:"by_effort"`
	ByServiceTier map[string]Bucket `json:"by_service_tier"`
	BySpeed       map[string]Bucket `json:"by_speed"`
}

// Summarize builds an Aggregate from records. Empty attribute keys (no effort,
// no service tier, no speed) are skipped in their breakdown maps; model uses
// "unknown" when the record carries no model name.
func Summarize(records []registry.UsageRecord) Aggregate {
	a := Aggregate{
		ByHarness:     map[string]Bucket{},
		ByModel:       map[string]Bucket{},
		ByEffort:      map[string]Bucket{},
		ByServiceTier: map[string]Bucket{},
		BySpeed:       map[string]Bucket{},
	}
	for _, r := range records {
		a.Total.Add(r)
		if r.Sidechain {
			a.Sidechain.Add(r)
		}
		addTo(a.ByHarness, r.Harness, r)
		model := r.Model
		if model == "" {
			model = "unknown"
		}
		addTo(a.ByModel, model, r)
		if r.Effort != "" {
			addTo(a.ByEffort, r.Effort, r)
		}
		if r.ServiceTier != "" {
			addTo(a.ByServiceTier, r.ServiceTier, r)
		}
		if r.Speed != "" {
			addTo(a.BySpeed, r.Speed, r)
		}
	}
	return a
}

// addTo folds r into the bucket keyed by key (creating it if needed).
func addTo(m map[string]Bucket, key string, r registry.UsageRecord) {
	b := m[key]
	b.Add(r)
	m[key] = b
}

// Models returns the model names present in the aggregate, sorted, for
// deterministic iteration.
func (a Aggregate) Models() []string {
	out := make([]string, 0, len(a.ByModel))
	for m := range a.ByModel {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}
