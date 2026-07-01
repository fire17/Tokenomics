package data

import (
	"path/filepath"
	"testing"
)

// claudeFixtureRoot is the injected fixture root standing in for
// ~/.claude/projects during deterministic tests.
func claudeFixtureRoot() string { return filepath.Join("testdata", "claude", "projects") }

// VAL-DATA-CLAUDE-001: the parser sums turn-level usage exactly once — it does
// NOT add usage.iterations[] (double-count) and does NOT count a duplicate
// requestId twice.
func TestParseClaude_NoDoubleCountNoDuplicate(t *testing.T) {
	recs, err := ParseClaude(claudeFixtureRoot())
	if err != nil {
		t.Fatalf("ParseClaude: %v", err)
	}
	// The fixture has 5 records: an opus turn (with iterations[]), a DUPLICATE
	// requestId opus record, a user record, a sonnet turn, a haiku sidechain.
	// Only 3 unique assistant turns survive.
	if len(recs) != 3 {
		t.Fatalf("record count = %d, want 3 (dup requestId + user record dropped)", len(recs))
	}

	agg := Summarize(recs)
	opus := agg.ByModel["claude-opus-4-8"]
	if opus.Records != 1 {
		t.Errorf("opus record count = %d, want 1 (duplicate requestId collapsed)", opus.Records)
	}
	// Turn-level usage is input 100 / output 10 / cache_read 50 / cache_creation
	// 20. iterations[] duplicates those exact numbers, so a double-count would
	// show 200/20/100/40; the duplicate record carries 999s.
	if opus.InputTokens != 100 {
		t.Errorf("opus input = %d, want 100 (iterations[] must not be added, dup must not be counted)", opus.InputTokens)
	}
	if opus.OutputTokens != 10 {
		t.Errorf("opus output = %d, want 10", opus.OutputTokens)
	}
	if opus.CacheReadTokens != 50 {
		t.Errorf("opus cache_read = %d, want 50", opus.CacheReadTokens)
	}
	if opus.CacheCreationTokens != 20 {
		t.Errorf("opus cache_creation = %d, want 20", opus.CacheCreationTokens)
	}
	// Total is the turn sum once: 100+10+50+20 = 180.
	if opus.TotalTokens != 180 {
		t.Errorf("opus total = %d, want 180", opus.TotalTokens)
	}
}

// VAL-DATA-CLAUDE-002: each token category is attributed to the right bucket
// and model, including the 5m/1h cache-creation split, service_tier, speed,
// and the sidechain flag; aggregates are available per model.
func TestParseClaude_Categorization(t *testing.T) {
	recs, err := ParseClaude(claudeFixtureRoot())
	if err != nil {
		t.Fatalf("ParseClaude: %v", err)
	}
	agg := Summarize(recs)

	// Distinct models are bucketed independently.
	for _, m := range []string{"claude-opus-4-8", "claude-sonnet-5", "claude-haiku-4-5"} {
		if _, ok := agg.ByModel[m]; !ok {
			t.Errorf("model %q missing from per-model aggregate", m)
		}
	}

	opus := agg.ByModel["claude-opus-4-8"]
	if opus.CacheCreation5mTokens != 15 || opus.CacheCreation1hTokens != 5 {
		t.Errorf("opus cache-creation split = 5m:%d/1h:%d, want 15/5", opus.CacheCreation5mTokens, opus.CacheCreation1hTokens)
	}

	sonnet := agg.ByModel["claude-sonnet-5"]
	if sonnet.InputTokens != 200 || sonnet.OutputTokens != 20 {
		t.Errorf("sonnet = in:%d/out:%d, want 200/20", sonnet.InputTokens, sonnet.OutputTokens)
	}

	// service_tier and speed are captured and aggregated.
	if st := agg.ByServiceTier["standard"]; st.Records != 2 { // opus + sonnet
		t.Errorf("service_tier=standard records = %d, want 2", st.Records)
	}
	if st := agg.ByServiceTier["priority"]; st.Records != 1 { // haiku sidechain
		t.Errorf("service_tier=priority records = %d, want 1", st.Records)
	}
	if sp := agg.BySpeed["standard"]; sp.Records != 1 { // only opus carries speed
		t.Errorf("speed=standard records = %d, want 1", sp.Records)
	}

	// The sidechain turn is flagged and separable.
	var sidechains int
	for _, r := range recs {
		if r.Sidechain {
			sidechains++
			if r.Model != "claude-haiku-4-5" {
				t.Errorf("unexpected sidechain model %q", r.Model)
			}
		}
	}
	if sidechains != 1 {
		t.Errorf("sidechain count = %d, want 1", sidechains)
	}
	if agg.Sidechain.TotalTokens != 6 {
		t.Errorf("sidechain bucket total = %d, want 6", agg.Sidechain.TotalTokens)
	}
}

// VAL-DATA-CLAUDE-001/002 evidence: a real run over ~/.claude/projects/**
// produces a nonzero token total with distinct models.
func TestParseClaude_RealLogs(t *testing.T) {
	roots := DefaultClaudeRoots()
	if len(roots) == 0 {
		t.Skip("no home dir")
	}
	recs, err := ParseClaude() // default roots = the live machine
	if err != nil {
		t.Fatalf("ParseClaude(real): %v", err)
	}
	if len(recs) == 0 {
		t.Skip("no Claude logs on this machine")
	}
	agg := Summarize(recs)
	if agg.Total.TotalTokens <= 0 {
		t.Fatalf("real Claude total tokens = %d, want > 0", agg.Total.TotalTokens)
	}
	t.Logf("real Claude: %d records, %d models, total %d tokens (input %d, output %d, cache_read %d, cache_creation %d)",
		agg.Total.Records, len(agg.ByModel), agg.Total.TotalTokens,
		agg.Total.InputTokens, agg.Total.OutputTokens, agg.Total.CacheReadTokens, agg.Total.CacheCreationTokens)
	for _, m := range agg.Models() {
		b := agg.ByModel[m]
		t.Logf("  model %-28s total %d", m, b.TotalTokens)
	}
}
