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
