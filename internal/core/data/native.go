package data

import (
	"context"
	"path/filepath"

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

func (p *NativeProvider) ID() string          { return "native" }
func (p *NativeProvider) DisplayName() string { return "Native log parser (Claude + Codex)" }

// Available always reports true: the native parser is stdlib-only and works
// with ccusage absent.
func (p *NativeProvider) Available(ctx context.Context) bool { return true }

// Records returns every normalized record from both harnesses, unfiltered.
// When caching is enabled it loads the per-file parse cache, serves unchanged
// files from it, refreshes changed/new entries, and flushes the cache — a warm
// launch reuses nearly all prior parsing. Cache problems degrade to a full
// re-parse and never change the result.
func (p *NativeProvider) Records(ctx context.Context) ([]registry.UsageRecord, error) {
	claudeCache, codexCache := p.openCaches()

	claude, err := ParseClaudeWith(ParseOptions{Roots: p.ClaudeRoots, Cache: claudeCache})
	if err != nil {
		return nil, err
	}
	codex, err := ParseCodexWith(ParseOptions{Roots: p.CodexRoots, Cache: codexCache})
	if err != nil {
		return nil, err
	}

	// Persist refreshed/pruned entries. A save error is non-fatal: the parse
	// already succeeded, we just lose the warm-cache benefit next time.
	_ = claudeCache.Save()
	_ = codexCache.Save()

	out := make([]registry.UsageRecord, 0, len(claude)+len(codex))
	out = append(out, claude...)
	out = append(out, codex...)
	return out, nil
}

// openCaches returns the Claude and Codex parse caches when caching is enabled,
// or nil stores (which the parsers treat as "no cache") otherwise. Claude and
// Codex use separate cache files so each source's pruning only ever considers
// its own files. A cache-dir resolution failure disables caching for this run
// rather than failing.
func (p *NativeProvider) openCaches() (claudeCache, codexCache *cache.Store) {
	if !p.useCache {
		return nil, nil
	}
	dir := p.cacheDir
	if dir == "" {
		d, err := cache.DefaultDir()
		if err != nil {
			return nil, nil
		}
		dir = d
	}
	return cache.Open(filepath.Join(dir, "parse-claude.json")),
		cache.Open(filepath.Join(dir, "parse-codex.json"))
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
