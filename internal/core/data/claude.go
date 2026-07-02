// Package data implements usage ingestion for the Tokenomics core engine: the
// native JSONL parsers for Claude Code and Codex, an aggregation helper, and
// the DataProvider implementations (native default + optional ccusage) that
// yield the normalized registry.UsageRecord handoff type.
//
// Parsing correctness (AGENTS.md) is the whole point of this package and the
// source of otherwise-silent wrong numbers:
//   - Claude: only type=="assistant" records carry tokens; sum the turn-level
//     message.usage and do NOT also add usage.iterations[] (that double-counts
//     the same turn); dedupe on requestId/uuid; flag sidechains.
//   - Codex: for token_count events take the LAST cumulative total_token_usage
//     per session (never sum events); exclude stale backup dirs.
//
// All input roots are injectable so the behavior is proven deterministically
// against fixtures, not only the live machine.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and the core registry/safeio packages, never a presentation/TUI
// package.
package data

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"tokenomics/internal/core/cache"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/safeio"
)

// ParseOptions configures a cached, parallel parse of one harness's logs. It is
// shared by the Claude and Codex parsers.
type ParseOptions struct {
	// Roots to scan; empty uses that harness's default roots.
	Roots []string
	// Cache is the optional persistent per-file parse cache. Nil disables caching
	// entirely (every file is parsed fresh) — the deterministic behavior the unit
	// tests and injected-fixture paths rely on.
	Cache *cache.Store
	// Workers caps the parse worker pool; 0 uses runtime.NumCPU(). 1 forces a
	// serial parse (used to prove parallel == serial).
	Workers int
}

// DefaultClaudeRoots returns the default Claude usage roots to scan:
// ~/.claude/projects. It returns nil when the home dir cannot be resolved so
// callers degrade to "no data" rather than crash.
func DefaultClaudeRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return []string{filepath.Join(home, ".claude", "projects")}
}

// claudeLine is the subset of a Claude Code JSONL record the parser reads.
type claudeLine struct {
	Type        string `json:"type"`
	UUID        string `json:"uuid"`
	RequestID   string `json:"requestId"`
	IsSidechain bool   `json:"isSidechain"`
	AgentName   string `json:"agentName"`
	Timestamp   string `json:"timestamp"`
	Message     struct {
		Model string      `json:"model"`
		Usage claudeUsage `json:"usage"`
	} `json:"message"`
}

// claudeUsage is the turn-level token tally. iterations[] is intentionally NOT
// decoded: it is a per-sub-turn breakdown that already sums to these turn-level
// figures, so adding it would double-count the turn.
type claudeUsage struct {
	InputTokens              int64  `json:"input_tokens"`
	OutputTokens             int64  `json:"output_tokens"`
	CacheCreationInputTokens int64  `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64  `json:"cache_read_input_tokens"`
	ServiceTier              string `json:"service_tier"`
	Speed                    string `json:"speed"`
	CacheCreation            *struct {
		Ephemeral5m int64 `json:"ephemeral_5m_input_tokens"`
		Ephemeral1h int64 `json:"ephemeral_1h_input_tokens"`
	} `json:"cache_creation"`
}

// claudeCachedRec is one parsed assistant turn as stored in the per-file cache:
// the pre-dedup UsageRecord plus its dedup key (requestId→uuid, possibly ""). The
// GLOBAL dedup runs at re-assembly, not per file, so a cached file entry is a
// pure function of that file's bytes and stays valid regardless of what other
// files contain.
type claudeCachedRec struct {
	Key string               `json:"k"`
	Rec registry.UsageRecord `json:"r"`
}

// ParseClaude scans the given roots (default DefaultClaudeRoots when none are
// passed) for *.jsonl files, reads only type=="assistant" records, and returns
// one normalized UsageRecord per unique turn. Records are deduped on
// requestId, falling back to uuid; iterations[] is never added; sidechains are
// flagged. Files are parsed across a worker pool but discovered and re-assembled
// in deterministic walk order, so the result is byte-identical to a serial
// parse. A missing root is skipped (not an error); malformed lines are skipped
// so one bad line never sinks a whole file. See ParseClaudeWith for the cached
// form.
func ParseClaude(roots ...string) ([]registry.UsageRecord, error) {
	return ParseClaudeWith(ParseOptions{Roots: roots})
}

// ParseClaudeWith is ParseClaude with an injectable persistent cache and worker
// count. On a warm cache, files whose path+size+mtime are unchanged are served
// from the cache and never re-read; new or changed files are parsed and their
// entries refreshed. The output is identical to ParseClaude regardless of cache
// state or worker count.
func ParseClaudeWith(opts ParseOptions) ([]registry.UsageRecord, error) {
	roots := opts.Roots
	if len(roots) == 0 {
		roots = DefaultClaudeRoots()
	}
	files := collectClaudeFiles(roots)
	per := mapFilesParallel(files, opts.Workers, func(path string) []claudeCachedRec {
		return claudeFileCached(path, opts.Cache)
	})

	// Re-assembly is strictly sequential in walk order with a SINGLE dedup set
	// spanning every file and root — exactly the original ParseClaude semantics.
	var out []registry.UsageRecord
	seen := make(map[string]struct{})
	for _, recs := range per {
		for _, cr := range recs {
			// When both requestId and uuid are empty the record can't be keyed, so it
			// is always kept (never silently dropped).
			if cr.Key != "" {
				if _, dup := seen[cr.Key]; dup {
					continue
				}
				seen[cr.Key] = struct{}{}
			}
			out = append(out, cr.Rec)
		}
	}
	return out, nil
}

// collectClaudeFiles returns the *.jsonl files under roots in the exact order
// the original scan visited them: each root in turn, lexical within a root.
// Absent/unreadable roots and subtrees are skipped, never fatal.
func collectClaudeFiles(roots []string) []string {
	var files []string
	for _, root := range roots {
		if root == "" {
			continue
		}
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue // absent root → no data, not an error
		}
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // unreadable subtree → skip, keep going
			}
			if d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
				return nil
			}
			files = append(files, path)
			return nil
		})
	}
	return files
}

// claudeFileCached returns a file's parsed assistant records, reused from the
// cache when path+size+mtime all match, else parsed fresh and written back. A
// stat failure (e.g. the file vanished between walk and parse) yields no records,
// matching the original "unreadable file → skip" behavior. c may be nil (no
// caching). A corrupt cached value transparently falls back to a re-parse.
func claudeFileCached(path string, c *cache.Store) []claudeCachedRec {
	info, err := os.Stat(path)
	if err != nil {
		return nil
	}
	size, mtime := info.Size(), info.ModTime().UnixNano()
	if raw, hit := c.Lookup(path, size, mtime); hit {
		var recs []claudeCachedRec
		if json.Unmarshal(raw, &recs) == nil {
			return recs
		}
		// Corrupt cached value → fall through and re-parse this file.
	}
	recs := parseClaudeFileRecords(path)
	if raw, mErr := json.Marshal(recs); mErr == nil {
		c.Put(path, size, mtime, raw)
	}
	return recs
}

// ParseClaudeBytes parses ONE Claude Code JSONL log from its raw bytes, returning
// every unique-per-file assistant turn as a normalized UsageRecord. It drives the
// exact parse path the file reader uses (parseClaudeBytesRecords) — reading only
// type=="assistant" records, summing turn-level usage without adding
// iterations[], flagging sidechains — so quality's in-package FuzzParseClaude
// fuzzes the production parser rather than a stub (VAL-CORE-004, the Claude
// equivalent of ParseCodexBytes). Cross-file dedup is a re-assembly concern and
// is intentionally out of a single-buffer parse. It never panics on arbitrary
// input: malformed lines are skipped.
func ParseClaudeBytes(b []byte) []registry.UsageRecord {
	recs := parseClaudeBytesRecords(b)
	out := make([]registry.UsageRecord, 0, len(recs))
	for _, cr := range recs {
		out = append(out, cr.Rec)
	}
	return out
}

// parseClaudeFileRecords reads one JSONL file and returns every assistant turn
// as a claudeCachedRec (pre-dedup, dedup key attached). It reads the file, then
// delegates to parseClaudeBytesRecords so the byte-level parse is shared with the
// public ParseClaudeBytes fuzz seam.
func parseClaudeFileRecords(path string) []claudeCachedRec {
	b, err := safeio.ReadFile(path)
	if err != nil {
		return nil
	}
	return parseClaudeBytesRecords(b)
}

// parseClaudeBytesRecords is the byte-level Claude parser shared by the file
// reader and the ParseClaudeBytes fuzz seam. It is a pure function of the input
// bytes with no cross-file state, which is what makes per-file caching and
// parallelism safe and deterministic. Malformed lines are skipped; a scan error
// mid-buffer returns what was parsed so one bad line never sinks the whole log.
func parseClaudeBytesRecords(b []byte) []claudeCachedRec {
	var out []claudeCachedRec
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 0, 64*1024), 16*1024*1024) // lines can be large
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var rec claudeLine
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			continue // skip malformed line
		}
		if rec.Type != "assistant" {
			continue // only assistant records carry tokens
		}
		// Dedupe key: requestId, then uuid; empty means unkeyable (always kept).
		key := rec.RequestID
		if key == "" {
			key = rec.UUID
		}

		u := rec.Message.Usage
		ur := registry.UsageRecord{
			Harness:             "claude",
			Model:               rec.Message.Model,
			ServiceTier:         u.ServiceTier,
			Speed:               u.Speed,
			Timestamp:           parseTime(rec.Timestamp),
			Sidechain:           rec.IsSidechain || rec.AgentName != "",
			InputTokens:         u.InputTokens,
			OutputTokens:        u.OutputTokens,
			CacheReadTokens:     u.CacheReadInputTokens,
			CacheCreationTokens: u.CacheCreationInputTokens,
		}
		if u.CacheCreation != nil {
			ur.CacheCreation5mTokens = u.CacheCreation.Ephemeral5m
			ur.CacheCreation1hTokens = u.CacheCreation.Ephemeral1h
			// Fall back to the split sum only when the flat total is absent.
			if ur.CacheCreationTokens == 0 {
				ur.CacheCreationTokens = ur.CacheCreation5mTokens + ur.CacheCreation1hTokens
			}
		}
		// Claude categories are disjoint, so the honest total is their sum.
		ur.TotalTokens = ur.InputTokens + ur.OutputTokens + ur.CacheReadTokens + ur.CacheCreationTokens
		out = append(out, claudeCachedRec{Key: key, Rec: ur})
	}
	if err := sc.Err(); err != nil {
		return out // return what we parsed; a scan error mid-file isn't fatal
	}
	return out
}

// parseTime parses an RFC3339 timestamp, returning the zero time on failure so
// a bad timestamp never drops a record's tokens.
func parseTime(s string) time.Time {
	if s == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Time{}
}
