package engine

import (
	"context"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/registry"
)

// hasCaveat reports whether any Savings caveat contains substr.
func hasCaveat(caveats []string, substr string) bool {
	for _, c := range caveats {
		if strings.Contains(c, substr) {
			return true
		}
	}
	return false
}

// FIX 1: a model present in real usage but absent from the pricing catalog (a
// freshly-released model) is surfaced end-to-end — its name lands in
// Savings.UnpricedModels and an honest caveat names it — instead of silently
// costing its real tokens at $0 with no user-visible flag.
func TestAssemble_SurfacesUnpricedModels(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	recs := []registry.UsageRecord{
		{ // priced — contributes real cost
			Harness: "claude", Model: "claude-opus-4-8", Timestamp: now.Add(-time.Hour),
			InputTokens: 1_000_000, OutputTokens: 1_000_000, TotalTokens: 2_000_000,
		},
		{ // unpriced — a not-yet-in-catalog model
			Harness: "claude", Model: "claude-opus-99-unreleased", Timestamp: now.Add(-time.Hour),
			InputTokens: 500_000, OutputTokens: 500_000, TotalTokens: 1_000_000,
		},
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

	found := false
	for _, m := range snap.Savings.UnpricedModels {
		if m == "claude-opus-99-unreleased" {
			found = true
		}
	}
	if !found {
		t.Errorf("UnpricedModels = %v, want it to contain the unreleased model", snap.Savings.UnpricedModels)
	}
	if !hasCaveat(snap.Savings.Caveats, "unpriced model") {
		t.Errorf("caveats %v, want one naming the unpriced model(s)", snap.Savings.Caveats)
	}
	if !hasCaveat(snap.Savings.Caveats, "claude-opus-99-unreleased") {
		t.Errorf("unpriced caveat should name the model; caveats = %v", snap.Savings.Caveats)
	}
}

// FIX 1 (negative): when every used model is priced, UnpricedModels is empty
// (omitempty keeps the JSON clean) and no unpriced caveat is emitted.
func TestAssemble_NoUnpricedCaveatWhenAllPriced(t *testing.T) {
	now := time.Date(2026, 7, 1, 12, 0, 0, 0, time.UTC)
	snap, err := Assemble(context.Background(), Options{
		ToolVersion:   "test",
		Now:           now,
		Provider:      stubUsageProvider{recs: claudeUsage(now, 1)},
		DetectSources: stubDetectSources(),
	})
	if err != nil {
		t.Fatalf("Assemble: %v", err)
	}
	if len(snap.Savings.UnpricedModels) != 0 {
		t.Errorf("UnpricedModels = %v, want empty for an all-priced usage set", snap.Savings.UnpricedModels)
	}
	if hasCaveat(snap.Savings.Caveats, "unpriced model") {
		t.Errorf("no unpriced caveat expected when all models are priced; caveats = %v", snap.Savings.Caveats)
	}
}

// FIX 2: past the staleness threshold (measured against the injected clock, not
// wall time) the hand-maintained catalog's age is flagged; within the threshold
// it is not. The probe instants derive from the embedded default's own
// provenance access_date so a routine catalog re-verification never breaks
// this test.
func TestAssemble_PriceStalenessCaveat(t *testing.T) {
	cfg, err := config.Default()
	if err != nil {
		t.Fatalf("config.Default: %v", err)
	}
	access := cfg.Provenance.AccessDate.Time
	if access.IsZero() {
		t.Fatal("embedded default carries no provenance access_date")
	}
	fresh := access.AddDate(0, 0, 9)  // well inside the 30-day threshold
	stale := access.AddDate(0, 0, 76) // well past it

	freshSnap, err := Assemble(context.Background(), Options{
		ToolVersion: "test", Now: fresh,
		Provider: stubUsageProvider{recs: claudeUsage(fresh, 1)}, DetectSources: stubDetectSources(),
	})
	if err != nil {
		t.Fatalf("Assemble(fresh): %v", err)
	}
	if hasCaveat(freshSnap.Savings.Caveats, "may be stale") {
		t.Errorf("no staleness caveat expected 9 days after access_date; caveats = %v", freshSnap.Savings.Caveats)
	}

	staleSnap, err := Assemble(context.Background(), Options{
		ToolVersion: "test", Now: stale,
		Provider: stubUsageProvider{recs: claudeUsage(stale, 1)}, DetectSources: stubDetectSources(),
	})
	if err != nil {
		t.Fatalf("Assemble(stale): %v", err)
	}
	if !hasCaveat(staleSnap.Savings.Caveats, "may be stale") {
		t.Errorf("staleness caveat expected ~76 days after access_date; caveats = %v", staleSnap.Savings.Caveats)
	}
	if !hasCaveat(staleSnap.Savings.Caveats, access.Format("2006-01-02")) {
		t.Errorf("staleness caveat should cite the access_date %s; caveats = %v",
			access.Format("2006-01-02"), staleSnap.Savings.Caveats)
	}
}
