# Agent operational guidance (workers + validators MUST obey)

**Product:** Tokenomics — a Go CLI/TUI + headless backbone + enterprise control plane
that diagnoses and maximizes AI-harness token economics. This file is the durable
worker-rules contract for any agent editing this tree. The canonical steward charter
is `CLAUDE.md` (read its §5 hard rules first); on conflict, CLAUDE.md + disk truth win.

> History: until 2026-07-06 this file was a symlink into the (now sealed) Zenith
> mission runtime. It is now a real file; mission-specific state was dropped, the
> durable rules below were kept.

## Hard rules
1. **Read-only on user/harness data.** Never write to or modify `~/.claude/*`,
   `~/.codex/*`, the `cship` binary/config, or any harness data. They are READ-ONLY
   data sources. The tool's own writes go ONLY under the tool's config dir
   (`~/.config/tokenomics/`) via `safeio.ConfigPath`. Never scan the bare home dir
   (`find/grep/ls` on `~`) — macOS TCC prompts; targeted known paths only.
2. **Architecture boundary is enforced.** Core engine packages (`internal/core/*`)
   MUST NOT import any presentation/TUI package. Presentation depends on core; never
   the reverse. Core emits a single typed, JSON-serializable snapshot
   (`SchemaVersion "1"`, byte-deterministic — additive omitempty growth only).
3. **Single-writer files:** `RELEASE_NOTES.md` + `internal/version/version.go` are
   rolled by the main/orchestrator session ONLY — report, don't edit.
4. **Off-limits:** `AutoCompact/` at repo root (a separate Creation living in-tree)
   and the frozen `*-done` branches.
5. **Economic honesty.** Compute multipliers LIVE from real usage; never hardcode
   headline numbers. Estimates carry visible caveat labels; unknown/unpriced degrades
   honestly (never silent $0-that-looks-real, never falsely green detection).
6. **Config-driven economics.** Prices, modifiers, plan costs, weights, provenance +
   access dates live in editable data files (embedded defaults OK). Logic reads the
   table; numbers are not hardcoded in logic.
7. **No secrets in output/logs (VAL-SAFETY-001).** Never print credential/API-key/token
   VALUES — including headless JSON, stderr, and logs. Degrade to "unknown", never crash.

## Data-parsing correctness (these cause silent wrong numbers)
- **Claude:** only `type=="assistant"` records carry tokens. Sum **turn-level**
  `message.usage`; do NOT also add `usage.iterations[]` (double-counts the turn).
  Dedupe on `requestId`/`uuid`. Glob `~/.claude/projects/**/*.jsonl`. Flag sidechains
  (`isSidechain`/`agent-name`). No `costUSD` field exists → compute cost.
- **Codex:** prefer rollout JSONL `~/.codex/sessions/**/rollout-*.jsonl`; for
  `event_msg` `payload.type=="token_count"` take the **LAST** event's cumulative
  `total_token_usage` per session (do NOT sum events). Filter backup dirs. Plan tier =
  `rate_limits.plan_type` (no credentials needed).

## Environment notes
- Go 1.26; Charm v2 import paths are **`charm.land/{bubbletea,lipgloss,bubbles,huh,glamour}/v2`**
  (NOT `github.com/charmbracelet/...`).
- **`timeout` is NOT installed** on this Mac — use `curl --max-time N` or `gtimeout`.
- ccusage (`npx ccusage@latest … --json`) is an OPTIONAL provider; native parsing must
  work without it.

## Validation discipline
- Real user-facing behavior is proven on the REAL surface: build the binary and drive
  it (headless verbs, PTY captures) — not source inspection alone.
- Cost/parse correctness proven by golden/unit tests with hand-computed expected
  values and fixtures that specifically exercise no-double-count and last-not-sum.
- **Interactive TUI proof:** `teatest` model tests (programmatic keypresses → assert
  state/frame) PLUS at least one real-PTY capture. "Captured interaction" with no
  mechanism is NOT proof. (Load the `tui-evidence` skill.)
- **Testable seams required:** credential/account source, data providers, and
  detection inputs MUST be injectable so positive paths are provable with fixtures.
- Green styling is detection-driven (toggling detection toggles green); never falsely
  green — "unknown/NA" when undetectable.
- Missing required evidence, wrong surface, or skipped target = blocked/failed, not
  passed. Perf-budget checks can flake on a loaded box — rerun before believing a
  failure; PTY suite runs serialized (`-p 1`) with `--dev=false` + `TOKENOMICS_NOW`.
