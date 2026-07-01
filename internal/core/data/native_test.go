package data

import (
	"context"
	"testing"
	"time"

	"tokenomics/internal/core/registry"
)

// VAL-DATA-PROVIDER-001: the native provider is always available (stdlib-only,
// no ccusage) and yields the combined Claude + Codex normalized records from
// injectable roots.
func TestNativeProvider_FixtureRoots(t *testing.T) {
	p := &NativeProvider{
		ClaudeRoots: []string{claudeFixtureRoot()},
		CodexRoots:  []string{codexFixtureRoot()},
	}
	if !p.Available(context.Background()) {
		t.Fatal("native provider must always be available")
	}
	if p.ID() != "native" {
		t.Errorf("ID = %q, want native", p.ID())
	}
	res, err := p.Usage(context.Background(), registry.Query{})
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	// 3 Claude turns + 2 Codex sessions.
	if len(res.Records) != 5 {
		t.Fatalf("record count = %d, want 5 (3 claude + 2 codex)", len(res.Records))
	}
	agg := Summarize(res.Records)
	if agg.ByHarness["claude"].Records != 3 {
		t.Errorf("claude records = %d, want 3", agg.ByHarness["claude"].Records)
	}
	if agg.ByHarness["codex"].Records != 2 {
		t.Errorf("codex records = %d, want 2", agg.ByHarness["codex"].Records)
	}
	if agg.Total.TotalTokens <= 0 {
		t.Error("combined total should be > 0")
	}
}

// FilterWindow bounds records to the query window; a zero query is unbounded.
func TestFilterWindow(t *testing.T) {
	recs := []registry.UsageRecord{
		{Timestamp: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), TotalTokens: 1},
		{Timestamp: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), TotalTokens: 2},
		{Timestamp: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), TotalTokens: 3},
	}
	if got := FilterWindow(recs, registry.Query{}); len(got) != 3 {
		t.Errorf("unbounded query kept %d, want 3", len(got))
	}
	since := registry.Query{Since: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC)}
	got := FilterWindow(recs, since)
	if len(got) != 2 {
		t.Fatalf("since-bounded kept %d, want 2", len(got))
	}
	window := registry.Query{
		Since: time.Date(2026, 3, 1, 0, 0, 0, 0, time.UTC),
		Until: time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC),
	}
	if got := FilterWindow(recs, window); len(got) != 1 || got[0].TotalTokens != 2 {
		t.Errorf("windowed keep = %+v, want the single June record", got)
	}
}

// Summarize independently sums each category and tracks the sidechain subset.
func TestSummarize(t *testing.T) {
	recs := []registry.UsageRecord{
		{Harness: "claude", Model: "m1", InputTokens: 10, OutputTokens: 1, TotalTokens: 11, ServiceTier: "standard"},
		{Harness: "claude", Model: "m1", InputTokens: 20, OutputTokens: 2, TotalTokens: 22, ServiceTier: "standard", Sidechain: true},
		{Harness: "codex", Model: "m2", InputTokens: 5, OutputTokens: 5, TotalTokens: 10, Effort: "high"},
	}
	agg := Summarize(recs)
	if agg.Total.TotalTokens != 43 {
		t.Errorf("total = %d, want 43", agg.Total.TotalTokens)
	}
	if agg.ByModel["m1"].InputTokens != 30 {
		t.Errorf("m1 input = %d, want 30", agg.ByModel["m1"].InputTokens)
	}
	if agg.Sidechain.TotalTokens != 22 {
		t.Errorf("sidechain total = %d, want 22", agg.Sidechain.TotalTokens)
	}
	if agg.ByEffort["high"].Records != 1 {
		t.Errorf("effort high records = %d, want 1", agg.ByEffort["high"].Records)
	}
	if _, ok := agg.ByEffort[""]; ok {
		t.Error("empty effort key must be skipped")
	}
}
