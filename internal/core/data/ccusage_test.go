package data

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"tokenomics/internal/core/registry"
)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "ccusage", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return b
}

// MapCcusageClaude maps a ccusage Claude report into per-model records.
func TestMapCcusageClaude(t *testing.T) {
	recs, err := MapCcusageClaude(readFixture(t, "claude_daily.json"))
	if err != nil {
		t.Fatalf("MapCcusageClaude: %v", err)
	}
	if len(recs) != 2 {
		t.Fatalf("record count = %d, want 2 (one per model breakdown)", len(recs))
	}
	byModel := map[string]registry.UsageRecord{}
	for _, r := range recs {
		if r.Harness != "claude" {
			t.Errorf("harness = %q, want claude", r.Harness)
		}
		byModel[r.Model] = r
	}
	opus := byModel["claude-opus-4-8"]
	if opus.InputTokens != 100 || opus.OutputTokens != 10 || opus.CacheCreationTokens != 20 || opus.CacheReadTokens != 50 {
		t.Errorf("opus mapped = %+v, want in100/out10/cc20/cr50", opus)
	}
	if opus.TotalTokens != 180 {
		t.Errorf("opus total = %d, want 180", opus.TotalTokens)
	}
	if want := time.Date(2026, 6, 30, 0, 0, 0, 0, time.UTC); !opus.Timestamp.Equal(want) {
		t.Errorf("opus timestamp = %v, want %v (from period)", opus.Timestamp, want)
	}
}

// MapCcusageCodex maps a ccusage Codex report (models keyed by name) with the
// reasoning category preserved.
func TestMapCcusageCodex(t *testing.T) {
	recs, err := MapCcusageCodex(readFixture(t, "codex_daily.json"))
	if err != nil {
		t.Fatalf("MapCcusageCodex: %v", err)
	}
	if len(recs) != 1 {
		t.Fatalf("record count = %d, want 1", len(recs))
	}
	r := recs[0]
	if r.Harness != "codex" || r.Model != "gpt-5.4" {
		t.Errorf("harness/model = %q/%q, want codex/gpt-5.4", r.Harness, r.Model)
	}
	if r.InputTokens != 150 || r.OutputTokens != 30 || r.CacheReadTokens != 15 || r.ReasoningTokens != 7 || r.TotalTokens != 180 {
		t.Errorf("codex mapped = %+v, want in150/out30/cr15/reason7/total180", r)
	}
}

// VAL-DATA-CCUSAGE-001: with an injected runner and probe, the provider invokes
// ccusage per subcommand and maps the JSON into normalized records.
func TestCcusageProvider_InjectedRunner(t *testing.T) {
	claude := readFixture(t, "claude_daily.json")
	codex := readFixture(t, "codex_daily.json")
	p := &CcusageProvider{
		Probe: func(ctx context.Context) bool { return true },
		Runner: func(ctx context.Context, args ...string) ([]byte, error) {
			if len(args) > 0 && args[0] == "codex" {
				return codex, nil
			}
			return claude, nil
		},
	}
	if !p.Available(context.Background()) {
		t.Fatal("provider should be available with an affirmative probe")
	}
	res, err := p.Usage(context.Background(), registry.Query{})
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	// 2 claude models + 1 codex model.
	if len(res.Records) != 3 {
		t.Fatalf("mapped record count = %d, want 3", len(res.Records))
	}
	agg := Summarize(res.Records)
	if agg.ByHarness["claude"].TotalTokens == 0 || agg.ByHarness["codex"].TotalTokens == 0 {
		t.Errorf("expected nonzero claude and codex totals, got %+v", agg.ByHarness)
	}
}

// VAL-DATA-CCUSAGE-001: when ccusage is absent the provider reports unavailable
// and Usage is a graceful no-op (no crash, no error), so native still works.
func TestCcusageProvider_ForcedAbsent(t *testing.T) {
	called := false
	p := &CcusageProvider{
		Probe: func(ctx context.Context) bool { return false },
		Runner: func(ctx context.Context, args ...string) ([]byte, error) {
			called = true
			return nil, nil
		},
	}
	if p.Available(context.Background()) {
		t.Fatal("provider should be unavailable with a negative probe")
	}
	res, err := p.Usage(context.Background(), registry.Query{})
	if err != nil {
		t.Fatalf("forced-absent Usage returned error: %v", err)
	}
	if len(res.Records) != 0 {
		t.Errorf("forced-absent Usage returned %d records, want 0", len(res.Records))
	}
	if called {
		t.Error("runner must not be invoked when the provider is unavailable")
	}
}

// VAL-DATA-CCUSAGE-001 evidence: a live run invoking ccusage via npx produces
// JSON the provider maps into per-day/model usage. Skipped when npx is absent
// or in -short mode.
func TestCcusageProvider_LiveNpx(t *testing.T) {
	if testing.Short() {
		t.Skip("-short: skipping live npx ccusage run")
	}
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("npx not on PATH")
	}
	p := NewNpxCcusageProvider()
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	if !p.Available(ctx) {
		t.Skip("npx-based ccusage reported unavailable")
	}
	res, err := p.Usage(ctx, registry.Query{})
	if err != nil {
		t.Fatalf("live ccusage Usage: %v", err)
	}
	if len(res.Records) == 0 {
		t.Skip("ccusage returned no usage (no logs it can see)")
	}
	agg := Summarize(res.Records)
	if agg.Total.TotalTokens <= 0 {
		t.Fatalf("live ccusage total tokens = %d, want > 0", agg.Total.TotalTokens)
	}
	t.Logf("live ccusage via npx: %d records, %d models, total %d tokens",
		len(res.Records), len(agg.ByModel), agg.Total.TotalTokens)
}
