package data

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"

	"tokenomics/internal/core/cache"
	"tokenomics/internal/core/registry"
)

// NativeProvider is the default DataProvider: it parses the Claude and Codex
// logs directly with the stdlib and needs no external tool. Roots are
// injectable so tests can point it at fixtures; nil roots use the machine
// defaults (~/.claude/projects, ~/.codex/sessions).
//
// A persistent per-file parse cache makes a warm launch skip re-reading the
// hundreds of MB of immutable rollout JSONL. Caching is enabled only via the
// production constructor NewNativeProvider (which points it at the tool config
// dir); a bare &NativeProvider{...} — the form fixtures/tests use — has caching
// OFF so it never touches or prunes the real cache and stays fully deterministic.
type NativeProvider struct {
	ClaudeRoots []string
	CodexRoots  []string

	// useCache enables the persistent parse cache. cacheDir overrides its
	// location (empty → cache.DefaultDir, the tool config dir's cache/). Both are
	// unexported so only the production constructor (or the in-package cache tests)
	// can turn caching on.
	useCache bool
	cacheDir string
}

// NewNativeProvider returns a NativeProvider using the machine default roots
// with the persistent parse cache enabled (tool config dir).
func NewNativeProvider() *NativeProvider { return &NativeProvider{useCache: true} }

// compile-time proof the native provider satisfies the seam.
var _ registry.DataProvider = (*NativeProvider)(nil)

// ID returns the provider's stable registry identifier ("native").
func (p *NativeProvider) ID() string { return "native" }

// DisplayName returns the human-readable provider label.
func (p *NativeProvider) DisplayName() string { return "Native log parser (Claude + Codex)" }

// Available always reports true: the native parser is stdlib-only and works
// with ccusage absent.
func (p *NativeProvider) Available(ctx context.Context) bool { return true }

// Records returns every normalized record from both harnesses, unfiltered.
//
// Two cache levels stack. Level 1 (per-file): unchanged files are served from
// the parse cache instead of re-read. Level 2 (aggregate): a cheap fingerprint
// of the whole JSONL set (each file's path+size+mtime) keys the fully-assembled,
// deduped record slice — when it matches, the entire per-file open/parse/dedup
// pass is skipped, which is the dominant warm-launch cost. Any change to any
// file flips the fingerprint to a miss and forces a full, honest recompute
// (never a partial-stale result). The fingerprint is a pure function of the
// files on disk with NO clock term, so the cached records are byte-identical to
// a fresh parse and TOKENOMICS_NOW can never poison them — every time-window
// rollup happens downstream on these records. Cache problems at either level
// degrade to a full re-parse and never change the result. A cancelled ctx aborts
// promptly with ctx.Err().
func (p *NativeProvider) Records(ctx context.Context) ([]registry.UsageRecord, error) {
	if !p.useCache {
		return p.parse(ctx, nil, nil)
	}
	dir, ok := p.resolveCacheDir()
	if !ok {
		return p.parse(ctx, nil, nil) // cache dir unresolvable → parse without caching
	}

	// Level 2: aggregate fast path. Fingerprint the world, then try to serve the
	// assembled records straight from the aggregate cache.
	fp := aggregateFingerprint(ctx, p.claudeRoots(), p.codexRoots())
	if err := ctx.Err(); err != nil {
		return nil, err // cancelled while fingerprinting
	}
	aggPath := filepath.Join(dir, "aggregate.json")
	if fp != "" {
		if raw, hit := cache.LoadAggregate(aggPath, fp); hit {
			var out []registry.UsageRecord
			if json.Unmarshal(raw, &out) == nil {
				return out, nil // whole-world hit → skip per-file open/parse/dedup
			}
			// A corrupt aggregate value falls through to a full re-parse.
		}
	}

	// Miss: Level-1 cached parse, then refresh both cache levels.
	claudeCache := cache.Open(filepath.Join(dir, "parse-claude.json"))
	codexCache := cache.Open(filepath.Join(dir, "parse-codex.json"))
	out, err := p.parse(ctx, claudeCache, codexCache)
	if err != nil {
		return nil, err
	}
	// Persist refreshed/pruned entries. A save error is non-fatal: the parse
	// already succeeded, we just lose the warm-cache benefit next time.
	_ = claudeCache.Save()
	_ = codexCache.Save()
	if fp != "" {
		if raw, mErr := json.Marshal(out); mErr == nil {
			_ = cache.SaveAggregate(aggPath, fp, raw) // non-fatal
		}
	}
	return out, nil
}

// parse runs the Level-1 per-file parse of both harnesses (cc/xc nil → no
// caching) and returns the combined, deduped record slice in the stable
// claude-then-codex order.
func (p *NativeProvider) parse(ctx context.Context, cc, xc *cache.Store) ([]registry.UsageRecord, error) {
	claude, err := ParseClaudeWith(ctx, ParseOptions{Roots: p.ClaudeRoots, Cache: cc})
	if err != nil {
		return nil, err
	}
	codex, err := ParseCodexWith(ctx, ParseOptions{Roots: p.CodexRoots, Cache: xc})
	if err != nil {
		return nil, err
	}
	out := make([]registry.UsageRecord, 0, len(claude)+len(codex))
	out = append(out, claude...)
	out = append(out, codex...)
	return out, nil
}

// resolveCacheDir returns the cache directory when caching is enabled and the
// location resolves, else ("", false) so the caller parses without caching
// rather than failing.
func (p *NativeProvider) resolveCacheDir() (string, bool) {
	if !p.useCache {
		return "", false
	}
	dir := p.cacheDir
	if dir == "" {
		d, err := cache.DefaultDir()
		if err != nil {
			return "", false
		}
		dir = d
	}
	return dir, true
}

// claudeRoots / codexRoots return the EFFECTIVE roots the parse will scan, so the
// aggregate fingerprint covers exactly the same file set.
func (p *NativeProvider) claudeRoots() []string {
	if len(p.ClaudeRoots) == 0 {
		return DefaultClaudeRoots()
	}
	return p.ClaudeRoots
}

func (p *NativeProvider) codexRoots() []string {
	if len(p.CodexRoots) == 0 {
		return DefaultCodexRoots()
	}
	return p.CodexRoots
}

// aggregateFingerprintVersion tags the fingerprint algorithm. Bump it if the set
// of inputs folded into the digest changes (record-SHAPE changes are handled
// separately by the cache file's schema-version gate). Kept distinct so a stale
// aggregate from an older fingerprint scheme is treated as a clean miss.
const aggregateFingerprintVersion = 1

// aggregateFingerprint digests the whole JSONL set — each file's path, size, and
// mtime — into a hex string that changes iff any file is added, removed, or
// modified. It is deliberately clock-free: the value it guards (the assembled
// record slice) is a pure function of the file bytes, so folding the wall clock
// in would only cause needless misses and could NOT make the cache more correct.
// A file that vanishes between the walk and its stat is skipped, which shifts the
// fingerprint and forces a safe recompute. Returns "" (a guaranteed miss) if the
// context is cancelled or no files are found.
func aggregateFingerprint(ctx context.Context, claudeRoots, codexRoots []string) string {
	type meta struct {
		path        string
		size, modNS int64
	}
	files := append(collectClaudeFiles(ctx, claudeRoots), collectCodexFiles(ctx, codexRoots)...)
	if ctx.Err() != nil || len(files) == 0 {
		return ""
	}
	metas := make([]meta, 0, len(files))
	for _, f := range files {
		if ctx.Err() != nil {
			return ""
		}
		info, err := os.Stat(f)
		if err != nil {
			continue // vanished between walk and stat → drop it; a miss is safe
		}
		metas = append(metas, meta{f, info.Size(), info.ModTime().UnixNano()})
	}
	// Sort by path so the digest is independent of walk/root ordering.
	sort.Slice(metas, func(i, j int) bool { return metas[i].path < metas[j].path })
	h := sha256.New()
	fmt.Fprintf(h, "tokenomics-aggregate-v%d\n", aggregateFingerprintVersion)
	for _, m := range metas {
		fmt.Fprintf(h, "%s\x00%d\x00%d\n", m.path, m.size, m.modNS)
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Usage returns the records that fall inside the query window (unbounded when
// the query is zero).
func (p *NativeProvider) Usage(ctx context.Context, q registry.Query) (registry.UsageResult, error) {
	recs, err := p.Records(ctx)
	if err != nil {
		return registry.UsageResult{}, err
	}
	return registry.UsageResult{Records: FilterWindow(recs, q)}, nil
}

// FilterWindow keeps records whose timestamp lies within q. A zero Since/Until
// is unbounded on that side; a zero-timestamp record is kept only when the
// corresponding bound is unset (it can't be placed on a timeline otherwise).
func FilterWindow(recs []registry.UsageRecord, q registry.Query) []registry.UsageRecord {
	if q.Since.IsZero() && q.Until.IsZero() {
		return recs
	}
	out := recs[:0:0]
	for _, r := range recs {
		if !q.Since.IsZero() && r.Timestamp.Before(q.Since) {
			continue
		}
		if !q.Until.IsZero() && r.Timestamp.After(q.Until) {
			continue
		}
		out = append(out, r)
	}
	return out
}
