# Tokenomics

Suite of tools and skills to **maximize your token economics and efficiencies** for
AI coding harnesses (Claude Code, Codex, …) — enterprise & personal use.

Tokenomics is a Go CLI plus a headless backbone that diagnoses a harness's token
economics (usage, cost, savings, an optimization rating) and walks you toward
improvements. It ships as a single static binary.

> Status: **scaffold (mission-001, M1)**. The architecture backbone, typed
> snapshot, economics config, provider/registry seams, and the dual-frontend
> entrypoint are in place. Usage ingestion, real detection, the interactive TUI,
> questionnaire, and recommendation actions land in later milestones.

## Build & run

```sh
go build -o tokenomics ./cmd/tokenomics   # single static binary
./tokenomics --version                     # version
./tokenomics --help                        # usage
./tokenomics                               # render the dashboard
./tokenomics --json                        # headless: print the snapshot JSON contract
```

Requires Go 1.26+. `go vet ./...` and `go test ./...` are green.

## Architecture: a UI-agnostic core behind a frontend seam

The design principle is **do the recommended thing now, but stay generic so
alternatives are swappable candidates**. Concretely, the core engine never
imports presentation code; presentation depends on the core, never the reverse
(enforced by `internal/core/arch`).

```
                      ┌──────────────────────────────┐
                      │   internal/core (UI-agnostic) │
   data sources  ───► │  config · registry · providers│ ───►  snapshot.Snapshot
   (~/.claude, …)     │  economics · engine · safeio  │       (one typed value,
                      └──────────────────────────────┘        JSON-serializable)
                                     │
                 ┌───────────────────┴───────────────────┐
                 ▼                                         ▼
        internal/tui (Charm v2)                 cmd/tokenomics --json
        frontend-candidate #1                   headless JSON contract
                 │                                         │
          (Node+Ink, Python+Textual = documented future candidates,
           consuming the SAME snapshot/JSON contract — not built this mission)
```

### Package layout

| Package | Role | Imports presentation? |
| --- | --- | --- |
| `internal/core/snapshot` | the single typed `Snapshot` value (the core→frontend contract) | **never** |
| `internal/core/config` | editable, effective-dated economics table + date-aware cost | never |
| `internal/core/registry` | `HarnessProvider` / `DataProvider` interfaces + catalog registry (open-closed) | never |
| `internal/core/providers` | Claude/Codex harness stubs, native/ccusage data stubs, default catalog | never |
| `internal/core/economics` | compounding tokenomics multiplier (pure fn of the active-method set) + grade | never |
| `internal/core/safeio` | read-only harness reads; tool writes scoped to its own config dir | never |
| `internal/core/engine` | assembles the one `Snapshot` from the core sub-engines | never |
| `internal/core/arch` | test that enforces "core has zero presentation imports" | never |
| `internal/tui` | Charm v2 renderer — **frontend-candidate #1** | yes (only here) |
| `cmd/tokenomics` | entrypoint + flags; picks a frontend (TUI or `--json`) | — |

## Frontend-candidate seam & the JSON contract

The Charm TUI is **one frontend behind a clear seam**. Both the TUI and the
headless entrypoint consume exactly one value — `snapshot.Snapshot` — and the
core produces it without knowing which frontend will render it.

**The JSON contract is the stable interface an alternate frontend reads.** Run
`tokenomics --json` to get it. Its top-level shape (see
`internal/core/snapshot/snapshot.go` for the typed source of truth):

```jsonc
{
  "schema_version": "1",          // bump when the shape changes
  "generated_at": "2026-07-01T12:30:00Z",
  "system":   { "os", "arch", "hostname", "tool_version", "go_version" },
  "harnesses": [ { "name", "present", "version", "plan", "models": [...], "totals", "cost_usd" } ],
  "windows":  { "day", "week", "month", "total" },          // each: { tokens, cost_usd }
  "savings":  { "cache_usd", "plan_subsidy_multiplier", "model_swap_usd",
                "compaction_pct", "total_usd", "caveats": [...] },
  "rating":   { "score", "grade", "tokenomics_multiplier", "components": [...] },
  "detection":{ "auth_mode", "plan_confidence", "methods": [...] },
  "catalog":  [ { "id", "title", "category", "present", "token_multiplier",
                  "cost_multiplier", "action_options": [...] } ]
}
```

The encoding is **deterministic** (fixed field order, no maps in the snapshot),
so the output is diff-stable and round-trips (`Snapshot.JSON` ⇄
`snapshot.Parse`).

### How to add a frontend candidate

1. Read the JSON from `tokenomics --json` (or, in-process for a Go frontend,
   call `engine.Assemble` and consume the returned `snapshot.Snapshot`).
2. Render it however you like (Node+Ink, Python+Textual, a web page). The core
   is untouched; you depend only on the `schema_version`-tagged contract.
3. Nothing in the core needs to change. (Alternate frontends are **out of scope**
   this mission — only the seam + this documentation are delivered.)

## Extending the core (open-closed)

Adding a harness, data source, or recommendation is registration, not surgery:

- **Harness** — implement `registry.HarnessProvider` and register it in
  `providers.DefaultHarnesses()`. Existing providers are untouched. (Claude +
  Codex registered today.)
- **Data provider** — implement `registry.DataProvider` and register it in
  `providers.DefaultData()`. (Native log parser = reliable default; ccusage =
  optional alternate.)
- **Recommendation** — add a `registry.Recommendation` row (it carries
  token/cost multipliers and an action-options list) to
  `providers.defaultRecommendations()`, or register one at runtime.

The `internal/core/arch` test guarantees none of these can pull in a
presentation dependency.

## Economics config (editable, effective-dated)

All pricing/rating numbers live in data, not code (`internal/core/config/economics.json`,
embedded as the default). An operator may override it with an editable file at
`$XDG_CONFIG_HOME/tokenomics/economics.json` (default
`~/.config/tokenomics/economics.json`).

It holds per-model prices (input / output / cache-read / cache-write-5m /
cache-write-1h) with **effective dates**, modifiers (batch −50%, data-residency
×1.1, fast-mode), plan costs, rating weights/thresholds, the tokenizer ratio,
and provenance + access date. Cost lookup is **date-aware**: a usage record is
priced with the rate effective at its timestamp (e.g. Sonnet 5 intro 2/10 until
2026-08-31, then 3/15 from 2026-09-01). No pricing magic numbers live in the
cost logic — it reads the table.

## Honesty & safety invariants

- Economic figures are **computed or configurable estimates with caveats** — no
  fabricated savings, no hardcoded "40×/$8000"; the plan-subsidy multiplier is
  computed live from real usage.
- Harness data (`~/.claude`, `~/.codex`, cship) is **read-only**. The tool's own
  writes go only under its config dir (enforced by `safeio`).
- No secret/credential values are printed or logged, including in the headless
  JSON.

## Out of scope (this mission)

Real install/enable/setup of recommendations (text placeholders only); harnesses
beyond Claude + Codex (kept addable); Node+Ink / Python+Textual frontends
(documented candidates); real policy enforcement / central upload.
