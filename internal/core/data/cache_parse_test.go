package data

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"

	"tokenomics/internal/core/cache"
	"tokenomics/internal/core/registry"
)

// copyTree recursively copies src into dst (files 0644, dirs 0755) so a test can
// mutate fixtures (change mtime/size) without touching the shared testdata.
func copyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rErr := filepath.Rel(src, path)
		if rErr != nil {
			return rErr
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		b, rdErr := os.ReadFile(path)
		if rdErr != nil {
			return rdErr
		}
		return os.WriteFile(target, b, 0o644)
	})
	if err != nil {
		t.Fatalf("copyTree %s→%s: %v", src, dst, err)
	}
}

// requireEqualRecs fails unless the two record slices are deeply equal (same
// order, same values) — the correctness contract: caching and parallelism must
// never change the result.
func requireEqualRecs(t *testing.T, want, got []registry.UsageRecord, ctx string) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Fatalf("%s: records differ (want %d, got %d)\n want=%+v\n got=%+v", ctx, len(want), len(got), want, got)
	}
}

// codexRollout builds a minimal one-session rollout: a turn_context + a single
// cumulative token_count. model and total are the only varying fields.
func codexRollout(model string, total int) string {
	return `{"type":"turn_context","payload":{"model":"` + model + `","effort":"high"}}` + "\n" +
		`{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"total_tokens":` + strconv.Itoa(total) + `}}}}` + "\n"
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// buildClaudeTree copies the shared Claude fixture and adds a DUPLICATE project
// plus a fresh project, so the result exercises cross-file dedup (same
// requestIds appearing in two files) under the parallel worker pool.
func buildClaudeTree(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "claude", "projects")
	copyTree(t, claudeFixtureRoot(), root)
	// A byte-for-byte duplicate project: every requestId collides with the
	// original's, so global dedup must collapse them regardless of parse order.
	copyTree(t, filepath.Join(root, "demo"), filepath.Join(root, "demo-dup"))
	// A fresh project with its own unique assistant turn.
	writeFile(t, filepath.Join(root, "zeta", "s.jsonl"),
		`{"type":"assistant","requestId":"z-1","timestamp":"2026-01-05T00:00:00Z","message":{"model":"claude-sonnet-5","usage":{"input_tokens":7,"output_tokens":3}}}`+"\n")
	return root
}

// TestParse_ParallelEqualsSerial: parsing across the worker pool yields exactly
// the same records (order + values) as a strictly serial parse, for both
// harnesses. (correctness test d)
func TestParse_ParallelEqualsSerial(t *testing.T) {
	claudeRoot := buildClaudeTree(t)
	codexRoot := codexFixtureRoot()

	serialC, _ := ParseClaudeWith(context.Background(), ParseOptions{Roots: []string{claudeRoot}, Workers: 1})
	parC, _ := ParseClaudeWith(context.Background(), ParseOptions{Roots: []string{claudeRoot}, Workers: 8})
	requireEqualRecs(t, serialC, parC, "claude parallel==serial")

	serialX, _ := ParseCodexWith(context.Background(), ParseOptions{Roots: []string{codexRoot}, Workers: 1})
	parX, _ := ParseCodexWith(context.Background(), ParseOptions{Roots: []string{codexRoot}, Workers: 8})
	requireEqualRecs(t, serialX, parX, "codex parallel==serial")

	// The parallel result must also match the public ParseClaude/ParseCodex.
	pubC, _ := ParseClaude(claudeRoot)
	requireEqualRecs(t, serialC, pubC, "claude ParseClaude==serial")
	pubX, _ := ParseCodex(codexRoot)
	requireEqualRecs(t, serialX, pubX, "codex ParseCodex==serial")
}

// TestParse_CacheHitEqualsFreshParse: a cold cache-populating run and a warm
// (all-hit, reloaded-from-disk) run both equal a no-cache fresh parse. (a)
func TestParse_CacheHitEqualsFreshParse(t *testing.T) {
	claudeRoot := buildClaudeTree(t)
	codexRoot := filepath.Join(t.TempDir(), "codex")
	copyTree(t, codexFixtureRoot(), codexRoot)
	cacheDir := t.TempDir()
	cPath := filepath.Join(cacheDir, "claude.json")
	xPath := filepath.Join(cacheDir, "codex.json")

	// Reference: no cache at all.
	wantC, _ := ParseClaudeWith(context.Background(), ParseOptions{Roots: []string{claudeRoot}})
	wantX, _ := ParseCodexWith(context.Background(), ParseOptions{Roots: []string{codexRoot}})

	// Cold run: populate + persist the cache.
	cc, cx := cache.Open(cPath), cache.Open(xPath)
	coldC, _ := ParseClaudeWith(context.Background(), ParseOptions{Roots: []string{claudeRoot}, Cache: cc})
	coldX, _ := ParseCodexWith(context.Background(), ParseOptions{Roots: []string{codexRoot}, Cache: cx})
	if err := cc.Save(); err != nil {
		t.Fatal(err)
	}
	if err := cx.Save(); err != nil {
		t.Fatal(err)
	}
	requireEqualRecs(t, wantC, coldC, "claude cold-cache==fresh")
	requireEqualRecs(t, wantX, coldX, "codex cold-cache==fresh")

	// Warm run: reopen from disk (so values come from the file, not memory).
	cc2, cx2 := cache.Open(cPath), cache.Open(xPath)
	if cc2.Len() == 0 || cx2.Len() == 0 {
		t.Fatalf("warm cache empty (claude=%d codex=%d) — not persisted", cc2.Len(), cx2.Len())
	}
	warmC, _ := ParseClaudeWith(context.Background(), ParseOptions{Roots: []string{claudeRoot}, Cache: cc2})
	warmX, _ := ParseCodexWith(context.Background(), ParseOptions{Roots: []string{codexRoot}, Cache: cx2})
	requireEqualRecs(t, wantC, warmC, "claude warm-cache==fresh")
	requireEqualRecs(t, wantX, warmX, "codex warm-cache==fresh")
}

// TestParse_TouchInvalidatesOnlyThatEntry: after warming the cache, changing one
// file's stat (size+mtime) re-parses ONLY that file; an unchanged file is served
// from the cache even if its on-disk bytes were swapped under a preserved stat.
// (b)
func TestParse_TouchInvalidatesOnlyThatEntry(t *testing.T) {
	root := filepath.Join(t.TempDir(), "sessions")
	aPath := filepath.Join(root, "2026", "01", "01", "rollout-a.jsonl")
	bPath := filepath.Join(root, "2026", "01", "02", "rollout-b.jsonl")
	writeFile(t, aPath, codexRollout("gpt-aaa", 100))
	writeFile(t, bPath, codexRollout("gpt-bbb", 200))
	xPath := filepath.Join(t.TempDir(), "codex.json")

	// Cold: populate the cache with a=100, b=200.
	c1 := cache.Open(xPath)
	if _, err := ParseCodexWith(context.Background(), ParseOptions{Roots: []string{root}, Cache: c1}); err != nil {
		t.Fatal(err)
	}
	if err := c1.Save(); err != nil {
		t.Fatal(err)
	}

	// Swap B's CONTENT to a same-length payload but RESTORE its size+mtime, so its
	// stat identity is unchanged → the cache must still serve the OLD parse of B.
	bInfo, err := os.Stat(bPath)
	if err != nil {
		t.Fatal(err)
	}
	newB := codexRollout("gpt-zzz", 999) // same byte length as gpt-bbb/200
	if len(newB) != int(bInfo.Size()) {
		t.Fatalf("test setup: replacement B len %d != original %d", len(newB), bInfo.Size())
	}
	if err := os.WriteFile(bPath, []byte(newB), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(bPath, bInfo.ModTime(), bInfo.ModTime()); err != nil {
		t.Fatal(err)
	}

	// Change A materially (new size+mtime) → cache miss → re-parse A.
	if err := os.WriteFile(aPath, []byte(codexRollout("gpt-aaa", 4242)), 0o644); err != nil {
		t.Fatal(err)
	}

	// Warm run over the modified tree.
	c2 := cache.Open(xPath)
	got, err := ParseCodexWith(context.Background(), ParseOptions{Roots: []string{root}, Cache: c2})
	if err != nil {
		t.Fatal(err)
	}
	byModel := map[string]int64{}
	for _, r := range got {
		byModel[r.Model] = r.TotalTokens
	}
	// A was re-parsed → its NEW value.
	if byModel["gpt-aaa"] != 4242 {
		t.Errorf("A total = %d, want 4242 (changed file must be re-parsed)", byModel["gpt-aaa"])
	}
	// B kept its stat identity → served from cache → OLD value, NOT the swapped bytes.
	if byModel["gpt-bbb"] != 200 {
		t.Errorf("B total = %d, want 200 (unchanged stat must be served from cache)", byModel["gpt-bbb"])
	}
	if _, leaked := byModel["gpt-zzz"]; leaked {
		t.Errorf("gpt-zzz leaked: B was re-parsed despite an unchanged stat identity")
	}
}

// TestParse_CorruptCacheFallsBackToFullParse: a garbage cache file is ignored and
// the parse still returns the correct records. (c)
func TestParse_CorruptCacheFallsBackToFullParse(t *testing.T) {
	claudeRoot := buildClaudeTree(t)
	codexRoot := codexFixtureRoot()

	want, _ := ParseClaudeWith(context.Background(), ParseOptions{Roots: []string{claudeRoot}})
	wantX, _ := ParseCodexWith(context.Background(), ParseOptions{Roots: []string{codexRoot}})

	cPath := filepath.Join(t.TempDir(), "claude.json")
	xPath := filepath.Join(t.TempDir(), "codex.json")
	if err := os.WriteFile(cPath, []byte("}{ not valid json at all"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(xPath, []byte("]]]garbage"), 0o644); err != nil {
		t.Fatal(err)
	}

	gotC, _ := ParseClaudeWith(context.Background(), ParseOptions{Roots: []string{claudeRoot}, Cache: cache.Open(cPath)})
	gotX, _ := ParseCodexWith(context.Background(), ParseOptions{Roots: []string{codexRoot}, Cache: cache.Open(xPath)})
	requireEqualRecs(t, want, gotC, "claude corrupt-cache fallback")
	requireEqualRecs(t, wantX, gotX, "codex corrupt-cache fallback")
}

// TestNativeProvider_CachedRecordsEqualUncached: the production provider (cache
// on) returns exactly what a bare, cache-off provider returns — proving the
// wired-in cache never changes the snapshot's inputs. Cold then warm.
func TestNativeProvider_CachedRecordsEqualUncached(t *testing.T) {
	claudeRoot := buildClaudeTree(t)
	codexRoot := filepath.Join(t.TempDir(), "codex")
	copyTree(t, codexFixtureRoot(), codexRoot)

	uncached := &NativeProvider{ClaudeRoots: []string{claudeRoot}, CodexRoots: []string{codexRoot}}
	want, err := uncached.Records(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	cached := &NativeProvider{
		ClaudeRoots: []string{claudeRoot},
		CodexRoots:  []string{codexRoot},
		useCache:    true,
		cacheDir:    t.TempDir(),
	}
	cold, err := cached.Records(t.Context()) // cold: populates + saves the cache
	if err != nil {
		t.Fatal(err)
	}
	requireEqualRecs(t, want, cold, "provider cold-cache==uncached")

	warm, err := cached.Records(t.Context()) // warm: reads the just-written cache
	if err != nil {
		t.Fatal(err)
	}
	requireEqualRecs(t, want, warm, "provider warm-cache==uncached")
}
