package snapshot

import (
	"bytes"
	"reflect"
	"testing"
	"time"
)

// sample builds a fully-populated snapshot for round-trip/determinism tests.
// GeneratedAt is a fixed UTC instant so reflect.DeepEqual holds after a JSON
// round trip (RFC3339 with "Z" parses back to the time.UTC location).
func sample() Snapshot {
	return Snapshot{
		SchemaVersion: SchemaVersion,
		GeneratedAt:   time.Date(2026, 7, 1, 12, 30, 0, 0, time.UTC),
		System: SystemInfo{
			OS: "darwin", Arch: "arm64", Hostname: "host",
			ToolVersion: "0.1.0-dev", GoVersion: "go1.26.1",
		},
		Harnesses: []HarnessUsage{
			{
				Name: "claude", Present: true, Version: "2.1.197", Plan: "max20x",
				Models: []ModelUsage{
					{Model: "claude-opus-4-8", Tokens: TokenTotals{InputTokens: 100, OutputTokens: 50, CacheReadTokens: 10, CacheCreationTokens: 5, TotalTokens: 165}, CostUSD: 1.75},
				},
				Totals:  TokenTotals{InputTokens: 100, OutputTokens: 50, CacheReadTokens: 10, CacheCreationTokens: 5, TotalTokens: 165},
				CostUSD: 1.75,
			},
			{
				Name: "codex", Present: true, Version: "0.129", Plan: "pro",
				Models:  []ModelUsage{{Model: "gpt-5.5", Effort: "high", Tokens: TokenTotals{InputTokens: 20, OutputTokens: 10, TotalTokens: 30}, CostUSD: 0.1}},
				Totals:  TokenTotals{InputTokens: 20, OutputTokens: 10, TotalTokens: 30},
				CostUSD: 0.1,
			},
		},
		Windows: UsageWindows{
			Day:   WindowSummary{Tokens: TokenTotals{TotalTokens: 195}, CostUSD: 1.85},
			Week:  WindowSummary{Tokens: TokenTotals{TotalTokens: 195}, CostUSD: 1.85},
			Month: WindowSummary{Tokens: TokenTotals{TotalTokens: 195}, CostUSD: 1.85},
			Total: WindowSummary{Tokens: TokenTotals{TotalTokens: 195}, CostUSD: 1.85},
		},
		Savings: Savings{
			CacheUSD: 0.9, PlanSubsidyMultiplier: 12.5,
			SubsidizedUSD: 7800, SubsidizedTokens: 9_750_000,
			ModelSwapUSD:  0.3,
			CompactionPct: 70, TotalUSD: 1.2,
			Caveats: []string{"estimates pending usage ingestion"},
		},
		Rating: Rating{
			Score: 0, Grade: "N/A", TokenomicsMultiplier: 1.0,
			Components: []RatingComponent{{Name: "cache_hit", Weight: 30, Score: 0}},
		},
		Detection: Detection{
			AuthMode: "unknown", PlanConfidence: "unknown",
			Methods: []MethodStatus{{ID: "plan-arbitrage", Label: "Plan arbitrage", Present: false, Confidence: "unknown", Note: "pending detection"}},
		},
		Catalog: []CatalogEntry{
			{ID: "plan-arbitrage", Title: "Plan arbitrage", Category: "method", Present: false, Confidence: "unknown", TokenMultiplier: 1.0, CostMultiplier: 0.1, ActionOptions: []string{"View details"}},
		},
	}
}

// VAL-SNAPSHOT-002 / VAL-ARCH-002: Parse is the inverse of JSON() and the
// JSON→Parse→JSON round-trip is byte-stable — for any Snapshot s,
// JSON(Parse(JSON(s))) == JSON(s) byte-for-byte, over a fixture set (the
// invariant ETag caching and every downstream golden depend on, RES-9).
func TestSnapshotRoundTrip(t *testing.T) {
	// Structural round-trip on the primary fixture: Parse reproduces a
	// structurally-equal Snapshot.
	in := sample()
	data, err := in.JSON()
	if err != nil {
		t.Fatalf("JSON(): %v", err)
	}
	out, err := Parse(data)
	if err != nil {
		t.Fatalf("Parse(): %v", err)
	}
	if !reflect.DeepEqual(in, out) {
		t.Errorf("round trip not equal:\n in=%+v\nout=%+v", in, out)
	}
	if !out.GeneratedAt.Equal(in.GeneratedAt) {
		t.Errorf("GeneratedAt drifted: %v vs %v", in.GeneratedAt, out.GeneratedAt)
	}

	// Byte-for-byte JSON(Parse(JSON(s))) == JSON(s) over the fixture set.
	for i, s := range roundTripFixtures() {
		j1, err := s.JSON()
		if err != nil {
			t.Fatalf("fixture %d JSON(): %v", i, err)
		}
		parsed, err := Parse(j1)
		if err != nil {
			t.Fatalf("fixture %d Parse(): %v", i, err)
		}
		j2, err := parsed.JSON()
		if err != nil {
			t.Fatalf("fixture %d re-JSON(): %v", i, err)
		}
		if !bytes.Equal(j1, j2) {
			t.Errorf("fixture %d: JSON(Parse(JSON(s))) not byte-equal to JSON(s):\n j1=%s\n j2=%s", i, j1, j2)
		}
	}
}

// VAL-ARCH-002: serialization is deterministic — same value, same bytes.
func TestSnapshotDeterministic(t *testing.T) {
	in := sample()
	a, err := in.JSON()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		b, err := in.JSON()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(a, b) {
			t.Fatalf("non-deterministic JSON on iteration %d", i)
		}
	}
	// And a re-marshal of the parsed value matches the original bytes.
	out, err := Parse(a)
	if err != nil {
		t.Fatal(err)
	}
	c, err := out.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, c) {
		t.Error("re-marshal of parsed snapshot differs from original bytes")
	}
}

func TestSnapshotJSONShape(t *testing.T) {
	data, err := sample().JSON()
	if err != nil {
		t.Fatal(err)
	}
	// The stable contract keys a non-Go frontend reads (VAL-ARCH-003).
	for _, key := range []string{
		`"schema_version"`, `"generated_at"`, `"system"`, `"harnesses"`,
		`"windows"`, `"savings"`, `"rating"`, `"detection"`, `"catalog"`,
		`"tokenomics_multiplier"`, `"plan_subsidy_multiplier"`, `"action_options"`,
		`"subsidized_usd"`, `"subsidized_tokens"`,
		`"next_best_action"`, `"rec_key"`, `"rec_name"`, `"projected_multiplier"`,
		`"projected_monthly_usd_gain"`, `"wasted_pct"`,
	} {
		if !bytes.Contains(data, []byte(key)) {
			t.Errorf("snapshot JSON missing key %s", key)
		}
	}
}
