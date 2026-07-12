package main

import (
	"encoding/json"
	"reflect"
	"testing"

	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/store"
)

// TestPushUsageRow_JSONParityWithStore pins the local pushUsageRow shape to the
// server-side store.UsageRow it is unmarshaled into at POST /v1/report. pushUsageRow
// is deliberately NOT store.UsageRow (importing internal/store would link the
// server's SQLite store into the CLI binary), so this guards against the two wire
// shapes ever drifting: a row marshaled from pushUsageRow must decode 1:1 into a
// store.UsageRow, and round-trip byte-identically.
func TestPushUsageRow_JSONParityWithStore(t *testing.T) {
	pr := pushUsageRow{
		Model:              "claude-opus-4-8",
		InputTokens:        4000,
		OutputTokens:       2000,
		CacheReadTokens:    1500,
		CacheWrite5mTokens: 300,
		CacheWrite1hTokens: 120,
	}
	b, err := json.Marshal(pr)
	if err != nil {
		t.Fatalf("marshal pushUsageRow: %v", err)
	}
	var sr store.UsageRow
	if err := json.Unmarshal(b, &sr); err != nil {
		t.Fatalf("unmarshal into store.UsageRow: %v", err)
	}
	want := store.UsageRow{
		Model: pr.Model, InputTokens: pr.InputTokens, OutputTokens: pr.OutputTokens,
		CacheReadTokens: pr.CacheReadTokens, CacheWrite5mTokens: pr.CacheWrite5mTokens,
		CacheWrite1hTokens: pr.CacheWrite1hTokens,
	}
	if sr != want {
		t.Fatalf("store.UsageRow decode = %+v, want %+v (wire shape drifted)", sr, want)
	}
	// Reverse: a store.UsageRow marshals to the exact bytes pushUsageRow does.
	sb, _ := json.Marshal(want)
	if string(sb) != string(b) {
		t.Fatalf("byte mismatch:\n store: %s\n push:  %s", sb, b)
	}
}

// TestUsageRowsFromSnapshot_AggregatesByModel proves the snapshot→rows reduction:
// tokens sum across harnesses AND effort levels for the same model, rows sort by
// model, combined cache-creation tokens land in the 5m write tier (the engine's
// own lumping convention so a server re-derivation matches), and a zero-token
// model is omitted.
func TestUsageRowsFromSnapshot_AggregatesByModel(t *testing.T) {
	snap := snapshot.Snapshot{
		Harnesses: []snapshot.HarnessUsage{
			{
				Name: "claude",
				Models: []snapshot.ModelUsage{
					{Model: "opus", Effort: "high", Tokens: snapshot.TokenTotals{
						InputTokens: 1000, OutputTokens: 400, CacheReadTokens: 200, CacheCreationTokens: 50,
					}},
					{Model: "opus", Effort: "low", Tokens: snapshot.TokenTotals{
						InputTokens: 500, OutputTokens: 100,
					}},
					{Model: "sonnet", Tokens: snapshot.TokenTotals{InputTokens: 300, OutputTokens: 90}},
					{Model: "empty", Tokens: snapshot.TokenTotals{}},          // omitted
					{Model: "", Tokens: snapshot.TokenTotals{InputTokens: 9}}, // skipped: no name
				},
			},
			{
				Name: "codex",
				Models: []snapshot.ModelUsage{
					{Model: "opus", Tokens: snapshot.TokenTotals{InputTokens: 250, CacheCreationTokens: 10}},
				},
			},
		},
	}
	rows := usageRowsFromSnapshot(snap)
	if len(rows) != 2 {
		t.Fatalf("rows = %+v, want 2 (opus, sonnet)", rows)
	}
	// Sorted by model: opus before sonnet.
	if rows[0].Model != "opus" || rows[1].Model != "sonnet" {
		t.Fatalf("order = %s,%s want opus,sonnet", rows[0].Model, rows[1].Model)
	}
	opus := rows[0]
	want := pushUsageRow{
		Model:       "opus",
		InputTokens: 1000 + 500 + 250, OutputTokens: 400 + 100,
		CacheReadTokens: 200, CacheWrite5mTokens: 50 + 10, // combined creation → 5m tier
	}
	if !reflect.DeepEqual(opus, want) {
		t.Fatalf("opus row = %+v, want %+v", opus, want)
	}
}
