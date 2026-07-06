package data

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"
)

// manyClaudeFiles writes n one-turn Claude logs (each a unique requestId so none
// dedupe away) under a fresh root and returns it. n is chosen large enough that
// a full parse is comfortably measurable, so a mid-parse cancel is observable.
func manyClaudeFiles(t *testing.T, n int) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "projects")
	for i := 0; i < n; i++ {
		line := fmt.Sprintf(
			`{"type":"assistant","requestId":"r-%d","timestamp":"2026-01-05T00:00:00Z","message":{"model":"claude-sonnet-5","usage":{"input_tokens":%d,"output_tokens":%d}}}`,
			i, i%97+1, i%13+1) + "\n"
		writeFile(t, filepath.Join(root, fmt.Sprintf("p%04d", i%50), fmt.Sprintf("s%05d.jsonl", i)), line)
	}
	return root
}

// A context cancelled BEFORE the parse begins short-circuits deterministically:
// the walk and worker pool both see it done and the parser returns ctx.Err()
// with no records — never a half-parsed partial. Proven for both harnesses and
// the end-to-end provider (which also fingerprints under the same ctx).
func TestParse_PreCancelledContextAborts(t *testing.T) {
	claudeRoot := manyClaudeFiles(t, 200)
	codexRoot := codexFixtureRoot()

	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel up front

	if recs, err := ParseClaudeWith(ctx, ParseOptions{Roots: []string{claudeRoot}}); !errors.Is(err, context.Canceled) || recs != nil {
		t.Fatalf("ParseClaudeWith: err=%v recs=%d, want context.Canceled and nil", err, len(recs))
	}
	if recs, err := ParseCodexWith(ctx, ParseOptions{Roots: []string{codexRoot}}); !errors.Is(err, context.Canceled) || recs != nil {
		t.Fatalf("ParseCodexWith: err=%v recs=%d, want context.Canceled and nil", err, len(recs))
	}

	// End-to-end through the cache-enabled provider: the aggregate fingerprint
	// pass must also honor the cancelled ctx and propagate the error.
	p := &NativeProvider{
		ClaudeRoots: []string{claudeRoot},
		CodexRoots:  []string{codexRoot},
		useCache:    true,
		cacheDir:    t.TempDir(),
	}
	if recs, err := p.Records(ctx); !errors.Is(err, context.Canceled) || recs != nil {
		t.Fatalf("provider.Records: err=%v recs=%d, want context.Canceled and nil", err, len(recs))
	}
}

// A cancel that fires MID-parse aborts a large parse promptly rather than running
// to completion: with a deadline set to a fraction of a full parse, the parser
// returns a context error well before the uncancelled baseline would finish.
func TestParse_MidParseCancelStopsEarly(t *testing.T) {
	root := manyClaudeFiles(t, 3000)

	// Baseline: an uncancelled full parse (also warms the OS page cache, so the
	// cancelled run below is if anything faster — never slower — than this).
	start := time.Now()
	full, err := ParseClaudeWith(context.Background(), ParseOptions{Roots: []string{root}})
	if err != nil {
		t.Fatalf("baseline parse: %v", err)
	}
	baseline := time.Since(start)
	if len(full) != 3000 {
		t.Fatalf("baseline parsed %d records, want 3000", len(full))
	}
	if baseline < 30*time.Millisecond {
		t.Skipf("baseline parse too fast (%v) to observe a mid-parse abort reliably", baseline)
	}

	// Deadline at a fraction of the baseline → the parse must be interrupted.
	ctx, cancel := context.WithTimeout(context.Background(), baseline/6)
	defer cancel()
	start = time.Now()
	recs, err := ParseClaudeWith(ctx, ParseOptions{Roots: []string{root}})
	elapsed := time.Since(start)

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("mid-parse: err=%v, want context.DeadlineExceeded (a completed parse would return nil)", err)
	}
	if recs != nil {
		t.Fatalf("mid-parse returned %d records, want nil (aborted, no partial)", len(recs))
	}
	if elapsed >= baseline {
		t.Fatalf("cancelled parse took %v, not faster than the full baseline %v — abort was not prompt", elapsed, baseline)
	}
}
