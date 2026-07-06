// Package cache is the Tokenomics core's persistent per-file parse cache. It
// maps a source file (keyed by absolute path + mtime + size) to that file's
// already-parsed value, so a warm launch reuses prior work instead of
// re-reading and re-parsing hundreds of megabytes of immutable rollout JSONL on
// every start.
//
// The cache is deliberately dumb and generic: it stores opaque JSON values
// (json.RawMessage) and knows nothing about the record shapes it holds. The
// data package owns the value types and the marshal/unmarshal, so the cache
// never has to change when a record shape does — a single schema Version gate
// invalidates the whole file when those shapes are bumped.
//
// Correctness rules baked in:
//   - A hit requires path AND mtime AND size to match; any drift re-parses just
//     that file (the caller overwrites its entry).
//   - A missing, unreadable, corrupt, or version-mismatched cache file yields an
//     EMPTY store, i.e. a full re-parse — never a startup failure or wrong data.
//   - Save prunes entries never visited this run, so a deleted source file's
//     stale entry does not linger.
//
// This is a core engine package (VAL-ARCH-001): standard library only, plus the
// core safeio package for the tool's own config-dir policy. It never imports a
// presentation/TUI package, and its writes go ONLY under the tool config dir
// (AGENTS.md hard rule #1) — never into a harness data directory.
package cache
