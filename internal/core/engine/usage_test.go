package engine

import (
	"context"
	"os"
	"testing"
	"time"

	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/snapshot"
)

// stubUsageProvider yields a fixed record set regardless of the query window;
// the engine's windows() does the time filtering.
type stubUsageProvider struct{ recs []registry.UsageRecord }

func (stubUsageProvider) ID() string                         { return "stub" }
func (stubUsageProvider) DisplayName() string                { return "stub" }
func (stubUsageProvider) Available(context.Context) bool     { return true }
func (s stubUsageProvider) Usage(context.Context, registry.Query) (registry.UsageResult, error) {
	return registry.UsageResult{Records: s.recs}, nil
}

// stubDetectSources makes detection deterministically absent/unknown so the
// test asserts only usage-derived fields.
func stubDetectSources() *detect.Sources {
	return &detect.Sources{
		Home:         "",
		LookPath:     func(string) (string, bool) { return "", false },
		Run:          func(context.Context, string, ...string) (string, error) { return "", nil },
		FileExists:   func(string) bool { return false },
		ReadFile:     func(string) ([]byte, error) { return nil, os.ErrNotExist },
		Getenv:       func(string) string { return "" },
		Keychain:     func(string) (bool, error) { return false, nil },
		Account:      func() (detect.Account, bool) { return detect.Account{}, false },
		CodexRollout: func() (detect.CodexRollout, bool) { return detect.CodexRollout{}, false },
	}
}

// The engine ingests the selected provider's usage into the snapshot's rolling
// windows and per-harness/per-model totals.
func TestAssemble_IngestsUsageIntoWindowsAndHarnesses(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	recs := []registry.UsageRecord{
		{Harness: "claude", Model: "claude-opus-4-8", Timestamp: now.Add(-1 * time.Hour), InputTokens: 90, OutputTokens: 10, TotalTokens: 100},
		{Harness: "claude", Model: "claude-opus-4-8", Timestamp: now.Add(-10 * 24 * time.Hour), InputTokens: 180, OutputTokens: 20, TotalTokens: 200},
		{Harness: "codex", Model: "gpt-5.4", Effort: "high", Timestamp: now.Add(-1 * time.Hour), InputTokens: 45, OutputTokens: 5, TotalTokens: 50},
	}
	snap, err := Assemble(context.Background(), Options{
		ToolVersion:   "test",
		Now:           now,
		Provider:      stubUsageProvider{recs: recs},
		DetectSources: stubDetectSources(),
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}

	// Rolling windows: last 24h and 7d see the two recent turns (100+50=150);
	// the 10-day-old turn only enters the 30-day and total windows.
	if got := snap.Windows.Day.Tokens.TotalTokens; got != 150 {
		t.Errorf("day window total = %d, want 150", got)
	}
	if got := snap.Windows.Week.Tokens.TotalTokens; got != 150 {
		t.Errorf("week window total = %d, want 150", got)
	}
	if got := snap.Windows.Month.Tokens.TotalTokens; got != 350 {
		t.Errorf("month window total = %d, want 350", got)
	}
	if got := snap.Windows.Total.Tokens.TotalTokens; got != 350 {
		t.Errorf("total window total = %d, want 350", got)
	}

	claude := harnessByName(t, snap, "claude")
	if claude.Totals.TotalTokens != 300 {
		t.Errorf("claude totals = %d, want 300", claude.Totals.TotalTokens)
	}
	if len(claude.Models) != 1 || claude.Models[0].Model != "claude-opus-4-8" || claude.Models[0].Tokens.TotalTokens != 300 {
		t.Errorf("claude models = %+v, want single opus with 300", claude.Models)
	}

	codex := harnessByName(t, snap, "codex")
	if codex.Totals.TotalTokens != 50 {
		t.Errorf("codex totals = %d, want 50", codex.Totals.TotalTokens)
	}
	if len(codex.Models) != 1 || codex.Models[0].Effort != "high" {
		t.Errorf("codex models = %+v, want single gpt-5.4 effort high", codex.Models)
	}
}

// The engine builds a fixed-length trailing daily series (oldest→newest),
// bucketing records by UTC calendar date, pricing each day, and filling empty
// days with zeros so a sparkline has a stable, gap-free timeline.
func TestAssemble_BuildsDailySeries(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	recs := []registry.UsageRecord{
		{Harness: "claude", Model: "claude-opus-4-8", Timestamp: now.Add(-1 * time.Hour), InputTokens: 90, OutputTokens: 10, TotalTokens: 100},
		{Harness: "claude", Model: "claude-opus-4-8", Timestamp: now.Add(-10 * 24 * time.Hour), InputTokens: 180, OutputTokens: 20, TotalTokens: 200},
		{Harness: "codex", Model: "gpt-5.4", Timestamp: now.Add(-1 * time.Hour), InputTokens: 45, OutputTokens: 5, TotalTokens: 50},
	}
	snap, err := Assemble(context.Background(), Options{
		ToolVersion:   "test",
		Now:           now,
		Provider:      stubUsageProvider{recs: recs},
		DetectSources: stubDetectSources(),
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}

	ds := snap.DailySeries
	if len(ds) != dailySeriesDays {
		t.Fatalf("daily series length = %d, want %d", len(ds), dailySeriesDays)
	}
	// Oldest→newest ordering with the last point being today.
	for i := 1; i < len(ds); i++ {
		if ds[i-1].Date >= ds[i].Date {
			t.Fatalf("daily series not strictly ascending at %d: %s then %s", i, ds[i-1].Date, ds[i].Date)
		}
	}
	last := ds[len(ds)-1]
	if last.Date != "2026-07-01" || last.Tokens != 150 {
		t.Errorf("last daily point = %+v, want 2026-07-01 / 150 tokens", last)
	}
	if last.CostUSD <= 0 {
		t.Errorf("today's daily point should be priced > 0, got %.4f", last.CostUSD)
	}

	byDate := map[string]snapshot.DailyPoint{}
	for _, d := range ds {
		byDate[d.Date] = d
	}
	if d := byDate["2026-06-21"]; d.Tokens != 200 {
		t.Errorf("2026-06-21 tokens = %d, want 200", d.Tokens)
	}
	if d := byDate["2026-06-19"]; d.Tokens != 0 {
		t.Errorf("an empty day should carry zero tokens, got %d", d.Tokens)
	}
}

func harnessByName(t *testing.T, snap snapshot.Snapshot, name string) snapshot.HarnessUsage {
	t.Helper()
	for _, h := range snap.Harnesses {
		if h.Name == name {
			return h
		}
	}
	t.Fatalf("harness %q not found in snapshot", name)
	return snapshot.HarnessUsage{}
}
