package data

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"tokenomics/internal/core/cache"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/safeio"
)

// DefaultCodexRoots returns the default Codex usage roots to scan:
// ~/.codex/sessions. Sibling backup dirs (~/.codex/sessions_backup_*,
// ~/.codex/sessions copy update, ~/.codex_backup_*) are naturally outside this
// root; isCodexBackupPath additionally excludes any backup segment that appears
// under a scanned root (e.g. in fixtures).
func DefaultCodexRoots() []string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return nil
	}
	return []string{filepath.Join(home, ".codex", "sessions")}
}

// maxCodexRecordBytes caps how large a single rollout line we will JSON-parse.
// Genuine token_count / turn_context records are tiny; a line larger than this
// is treated as junk and skipped — but reading CONTINUES to later events so an
// oversized line never drops the session's last cumulative token_count.
const maxCodexRecordBytes = 16 * 1024 * 1024

// codexLine is the record envelope {type, timestamp, payload} of a rollout.
type codexLine struct {
	Type      string          `json:"type"`
	Timestamp string          `json:"timestamp"`
	Payload   json.RawMessage `json:"payload"`
}

// codexTurnContext carries the session model and reasoning effort.
type codexTurnContext struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// codexPayloadHeader peeks at payload.type to find token_count events.
type codexPayloadHeader struct {
	Type string `json:"type"`
}

// codexTokenUsage is the cumulative usage carried by a token_count event.
// cached_input_tokens is a subset of input_tokens and reasoning_output_tokens
// is a subset of output_tokens; total_tokens is the API's cumulative total.
type codexTokenUsage struct {
	InputTokens           int64 `json:"input_tokens"`
	CachedInputTokens     int64 `json:"cached_input_tokens"`
	OutputTokens          int64 `json:"output_tokens"`
	ReasoningOutputTokens int64 `json:"reasoning_output_tokens"`
	TotalTokens           int64 `json:"total_tokens"`
}

type codexTokenCountPayload struct {
	Type string `json:"type"`
	Info *struct {
		TotalTokenUsage *codexTokenUsage `json:"total_token_usage"`
	} `json:"info"`
}

// codexCachedRec is a session's parsed result as stored in the per-file cache:
// the normalized record plus the ok flag (a session with no usable token_count
// yields ok=false and contributes nothing). One rollout file is one session, so
// this is already a pure function of the file's bytes.
type codexCachedRec struct {
	OK  bool                 `json:"ok"`
	Rec registry.UsageRecord `json:"r,omitempty"`
}

// ParseCodex scans the given roots (default DefaultCodexRoots when none are
// passed) for rollout-*.jsonl session files and returns one normalized
// UsageRecord per session. For each session it uses the LAST token_count
// event's cumulative total_token_usage (never the sum of events) and attaches
// the session's turn_context model + effort. Files under a backup dir are
// excluded. Sessions are parsed across a worker pool but discovered and appended
// in deterministic walk order, so the result is byte-identical to a serial
// parse. Missing roots and malformed lines are skipped, never fatal. See
// ParseCodexWith for the cached form.
func ParseCodex(roots ...string) ([]registry.UsageRecord, error) {
	return ParseCodexWith(context.Background(), ParseOptions{Roots: roots})
}

// ParseCodexWith is ParseCodex with an injectable persistent cache and worker
// count, bounded by ctx. On a warm cache, session files whose path+size+mtime
// are unchanged are served from the cache and never re-read — old rollouts are
// immutable, so a warm launch skips essentially all Codex parsing. The output is
// identical to ParseCodex regardless of cache state or worker count. A cancelled
// ctx aborts at the next file boundary and returns ctx.Err() with no records.
func ParseCodexWith(ctx context.Context, opts ParseOptions) ([]registry.UsageRecord, error) {
	roots := opts.Roots
	if len(roots) == 0 {
		roots = DefaultCodexRoots()
	}
	files := collectCodexFiles(ctx, roots)
	if err := ctx.Err(); err != nil {
		return nil, err // cancelled during the walk
	}
	per := mapFilesParallel(ctx, files, opts.Workers, func(path string) codexCachedRec {
		return codexFileCached(path, opts.Cache)
	})
	if err := ctx.Err(); err != nil {
		return nil, err // cancelled during the parse → no half-parsed partial
	}
	var out []registry.UsageRecord
	for _, c := range per {
		if c.OK {
			out = append(out, c.Rec)
		}
	}
	return out, nil
}

// collectCodexFiles returns the rollout-*.jsonl session files under roots in the
// exact order and with the exact backup-pruning the original scan used: whole
// backup subtrees are skipped via SkipDir and individual backup-path files are
// filtered, per root, lexical within a root.
func collectCodexFiles(ctx context.Context, roots []string) []string {
	var files []string
	for _, root := range roots {
		if root == "" {
			continue
		}
		if ctx.Err() != nil {
			break
		}
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		// The callback never returns a non-skip error, so WalkDir's own return is
		// always nil here; discard it explicitly.
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return filepath.SkipAll // cancelled → stop descending this tree
			}
			if err != nil {
				return nil
			}
			// Only the portion BELOW the scanned root decides backup exclusion, so
			// an unrelated ancestor dir name (e.g. a home dir containing "copy")
			// never trips it (matches detect.defaultCodexRollout).
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				rel = path
			}
			if d.IsDir() {
				// Prune whole backup subtrees so we never descend into stale data.
				if path != root && isCodexBackupPath(rel) {
					return filepath.SkipDir
				}
				return nil
			}
			if !isRolloutFile(path) || isCodexBackupPath(rel) {
				return nil
			}
			files = append(files, path)
			return nil
		})
	}
	return files
}

// codexFileCached returns a session's parsed result, reused from the cache when
// path+size+mtime all match, else parsed fresh and written back. A parse error
// yields ok=false (contributes nothing), matching the original skip behavior. c
// may be nil (no caching). A corrupt cached value transparently re-parses.
func codexFileCached(path string, c *cache.Store) codexCachedRec {
	info, err := os.Stat(path)
	if err != nil {
		return codexCachedRec{}
	}
	size, mtime := info.Size(), info.ModTime().UnixNano()
	if raw, hit := c.Lookup(path, size, mtime); hit {
		var cr codexCachedRec
		if json.Unmarshal(raw, &cr) == nil {
			return cr
		}
		// Corrupt cached value → fall through and re-parse this file.
	}
	rec, ok, perr := parseCodexSession(path)
	cr := codexCachedRec{OK: perr == nil && ok, Rec: rec}
	if !cr.OK {
		cr.Rec = registry.UsageRecord{} // don't cache a partial record we won't use
	}
	if raw, mErr := json.Marshal(cr); mErr == nil {
		c.Put(path, size, mtime, raw)
	}
	return cr
}

// isRolloutFile reports whether base name is rollout-*.jsonl.
func isRolloutFile(path string) bool {
	base := filepath.Base(path)
	return strings.HasPrefix(base, "rollout-") && strings.HasSuffix(base, ".jsonl")
}

// isCodexBackupPath reports whether any path segment marks a stale backup dir:
// sessions_backup_*, sessions_update, *copy* (incl. "sessions copy update"), or
// a ~/.codex_backup_* ancestor.
func isCodexBackupPath(path string) bool {
	for _, seg := range strings.Split(filepath.ToSlash(path), "/") {
		if seg == "" {
			continue
		}
		lower := strings.ToLower(seg)
		switch {
		case strings.HasPrefix(seg, "sessions_backup_"):
			return true
		case seg == "sessions_update":
			return true
		case strings.Contains(lower, "copy"):
			return true
		case strings.HasPrefix(seg, ".codex_backup"):
			return true
		}
	}
	return false
}

// ParseCodexBytes parses ONE Codex rollout session from its raw bytes, returning
// the session's single normalized UsageRecord (ok=false when the session carries
// no usable token_count). It drives the exact >16 MB-line-bounded parse path the
// file reader uses (parseCodexSessionBytes) — no separate stub — so quality's
// in-package FuzzParseCodex fuzzes the production parser (VAL-CORE-004). It never
// panics on arbitrary input: malformed/oversized lines are skipped, matching the
// file path's behavior.
func ParseCodexBytes(b []byte) (registry.UsageRecord, bool, error) {
	return parseCodexSessionBytes(b)
}

// parseCodexSession returns the single normalized record for one rollout file,
// or ok=false when the session has no usable token_count. It reads the file, then
// delegates to parseCodexSessionBytes so the byte-level parse is shared with the
// public ParseCodexBytes fuzz seam.
func parseCodexSession(path string) (registry.UsageRecord, bool, error) {
	b, err := safeio.ReadFile(path)
	if err != nil {
		return registry.UsageRecord{}, false, err
	}
	rec, ok, _ := parseCodexSessionBytes(b)
	return rec, ok, nil
}

// parseCodexSessionBytes is the byte-level Codex session parser shared by the
// file reader and the ParseCodexBytes fuzz seam. It always returns a nil error
// (kept in the signature for symmetry with the file path); a session with no
// usable token_count is reported as ok=false, never an error.
func parseCodexSessionBytes(b []byte) (registry.UsageRecord, bool, error) {
	var (
		curModel, curEffort   string
		lastUsage             *codexTokenUsage
		lastModel, lastEffort string
		lastTs                string
	)
	// handle applies one rollout line to the running session state.
	handle := func(line []byte) {
		line = bytes.TrimSpace(line)
		if len(line) == 0 {
			return
		}
		var env codexLine
		if json.Unmarshal(line, &env) != nil {
			return
		}
		if env.Type == "turn_context" {
			var tc codexTurnContext
			if json.Unmarshal(env.Payload, &tc) == nil {
				// Model AND effort are sticky: a later turn_context that omits a
				// field keeps the prior value rather than resetting it to "".
				// Model AND effort are sticky: a later turn_context that omits a
				// field keeps the prior value rather than resetting it to "".
				if tc.Model != "" {
					curModel = tc.Model
				}
				if tc.Effort != "" {
					curEffort = tc.Effort
				}
			}
			return
		}
		// Any record whose payload.type is token_count carries usage.
		var head codexPayloadHeader
		if json.Unmarshal(env.Payload, &head) != nil || head.Type != "token_count" {
			return
		}
		var tcp codexTokenCountPayload
		if json.Unmarshal(env.Payload, &tcp) != nil {
			return
		}
		if tcp.Info == nil || tcp.Info.TotalTokenUsage == nil {
			return // empty token_count event — don't overwrite the last real one
		}
		// Take the LAST non-empty cumulative total (never sum events).
		usage := *tcp.Info.TotalTokenUsage
		lastUsage = &usage
		lastModel = curModel
		lastEffort = curEffort
		if env.Timestamp != "" {
			lastTs = env.Timestamp
		}
	}

	// Read lines WITHOUT a fatal length cap. A real rollout can contain a single
	// oversized line (>16MB); a length-capped bufio.Scanner would return
	// ErrTooLong and STOP, silently dropping every later token_count and
	// violating VAL-DATA-CODEX-001 ("use the LAST cumulative token_count").
	// bufio.Reader.ReadLine drains an over-long line chunk-by-chunk without
	// buffering it whole, so we skip parsing that junk line but keep scanning the
	// events after it.
	reader := bufio.NewReaderSize(bytes.NewReader(b), 64*1024)
	var (
		buf     []byte
		tooLong bool
	)
	for {
		chunk, isPrefix, rerr := reader.ReadLine()
		if len(chunk) > 0 {
			if !tooLong && len(buf)+len(chunk) <= maxCodexRecordBytes {
				buf = append(buf, chunk...)
			} else {
				// Oversized line: stop buffering and drain the rest of it. A genuine
				// token_count/turn_context record is tiny, so this can only be junk.
				tooLong = true
			}
		}
		if isPrefix {
			continue // more of this same logical line is still to come
		}
		if !tooLong {
			handle(buf)
		}
		buf = buf[:0]
		tooLong = false
		if rerr != nil {
			break // io.EOF or a read error: every readable line has been processed
		}
	}
	if lastUsage == nil {
		return registry.UsageRecord{}, false, nil
	}

	total := lastUsage.TotalTokens
	if total == 0 {
		total = lastUsage.InputTokens + lastUsage.OutputTokens
	}
	rec := registry.UsageRecord{
		Harness:         "codex",
		Model:           lastModel,
		Effort:          lastEffort,
		Timestamp:       parseTime(lastTs),
		InputTokens:     lastUsage.InputTokens,
		OutputTokens:    lastUsage.OutputTokens,
		CacheReadTokens: lastUsage.CachedInputTokens,
		ReasoningTokens: lastUsage.ReasoningOutputTokens,
		TotalTokens:     total,
	}
	return rec, true, nil
}
