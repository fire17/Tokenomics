package data

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// TestNativeProvider_AggregateFastPath proves the Level-2 aggregate cache:
//  1. a cold run writes aggregate.json;
//  2. a warm run serves the assembled records straight from it — proven by
//     DELETING both per-file caches first, so only the aggregate can answer, and
//     the records still equal an uncached fresh parse (byte-for-byte);
//  3. changing a file drifts the fingerprint → a full, honest recompute that
//     reflects the change (never a partial-stale hit).
func TestNativeProvider_AggregateFastPath(t *testing.T) {
	claudeRoot := buildClaudeTree(t)
	codexRoot := filepath.Join(t.TempDir(), "codex")
	copyTree(t, codexFixtureRoot(), codexRoot)

	uncached := &NativeProvider{ClaudeRoots: []string{claudeRoot}, CodexRoots: []string{codexRoot}}
	want, err := uncached.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	cacheDir := t.TempDir()
	p := &NativeProvider{
		ClaudeRoots: []string{claudeRoot},
		CodexRoots:  []string{codexRoot},
		useCache:    true,
		cacheDir:    cacheDir,
	}

	// Cold: populates per-file caches AND the aggregate.
	cold, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	requireEqualRecs(t, want, cold, "aggregate cold==uncached")
	aggPath := filepath.Join(cacheDir, "aggregate.json")
	if _, err := os.Stat(aggPath); err != nil {
		t.Fatalf("aggregate.json not written after a cold run: %v", err)
	}

	// Remove the per-file caches so ONLY the aggregate can serve the warm run.
	for _, f := range []string{"parse-claude.json", "parse-codex.json"} {
		if err := os.Remove(filepath.Join(cacheDir, f)); err != nil {
			t.Fatalf("removing %s: %v", f, err)
		}
	}
	warm, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	requireEqualRecs(t, want, warm, "aggregate warm==uncached (served without per-file caches)")
	// The warm hit must not have re-created the per-file caches (it never opened them).
	if _, err := os.Stat(filepath.Join(cacheDir, "parse-claude.json")); !os.IsNotExist(err) {
		t.Fatal("a warm aggregate hit must not open/rewrite the per-file caches")
	}

	// Change a file → fingerprint drifts → recompute reflects the new record.
	writeFile(t, filepath.Join(claudeRoot, "zeta", "s.jsonl"),
		`{"type":"assistant","requestId":"z-1","timestamp":"2026-01-06T00:00:00Z","message":{"model":"claude-sonnet-5","usage":{"input_tokens":999,"output_tokens":111}}}`+"\n")
	uncached2 := &NativeProvider{ClaudeRoots: []string{claudeRoot}, CodexRoots: []string{codexRoot}}
	want2, err := uncached2.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got2, err := p.Records(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	requireEqualRecs(t, want2, got2, "aggregate recompute-after-change==uncached")
	// Sanity: the change actually moved the totals (guards against a stale hit).
	if Summarize(want).Total.TotalTokens == Summarize(want2).Total.TotalTokens {
		t.Fatal("test setup: the file change did not move totals")
	}
}

// TestAggregateFingerprint_StableAndClockIndependent proves the fingerprint is a
// pure function of the file set: two calls at different wall-clock instants yield
// the SAME digest (no clock term — the soundness guarantee that TOKENOMICS_NOW
// can never poison the aggregate), and an empty world yields "" (a guaranteed
// miss).
func TestAggregateFingerprint_StableAndClockIndependent(t *testing.T) {
	claudeRoot := buildClaudeTree(t)
	codexRoot := codexFixtureRoot()
	ctx := context.Background()

	fp1 := aggregateFingerprint(ctx, []string{claudeRoot}, []string{codexRoot})
	fp2 := aggregateFingerprint(ctx, []string{claudeRoot}, []string{codexRoot}) // a later instant
	if fp1 == "" {
		t.Fatal("fingerprint of a non-empty world must be non-empty")
	}
	if fp1 != fp2 {
		t.Fatalf("fingerprint is not clock-independent: %q != %q", fp1, fp2)
	}
	if len(fp1) != 64 { // hex-encoded SHA-256
		t.Fatalf("fingerprint length = %d, want 64 hex chars", len(fp1))
	}

	// Touching a file must change the digest.
	writeFile(t, filepath.Join(claudeRoot, "zeta", "s.jsonl"),
		`{"type":"assistant","requestId":"z-2","timestamp":"2026-01-07T00:00:00Z","message":{"model":"claude-sonnet-5","usage":{"input_tokens":1,"output_tokens":1}}}`+"\n")
	if fp3 := aggregateFingerprint(ctx, []string{claudeRoot}, []string{codexRoot}); fp3 == fp1 {
		t.Fatal("fingerprint must change when a file changes")
	}

	// An empty world → "" → a guaranteed miss (never a spurious shared key).
	if fp := aggregateFingerprint(ctx, []string{t.TempDir()}, []string{t.TempDir()}); fp != "" {
		t.Fatalf("empty-world fingerprint = %q, want \"\"", fp)
	}
}
