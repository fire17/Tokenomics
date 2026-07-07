# Tokenomics

Suite of tools and skills to **maximize your token economics and efficiencies** for
AI coding harnesses (Claude Code, Codex, …) — enterprise & personal use.

Tokenomics is a Go CLI plus a headless backbone that diagnoses a harness's token
economics — usage, cost, savings, and an optimization rating — and walks you
toward improvements. It ships as a single static binary.

> Status: **v0.1.x** — see `RELEASE_NOTES.md` for the current version and change
> log (`internal/version.Version` is the single source of truth). The UI-agnostic core, the typed
> JSON snapshot contract, native + ccusage data providers, harness/method
> detection, the interactive Charm TUI (dashboard · first-run questionnaire ·
> recommendations menu · side-by-side compare · settings), and the non-interactive
> headless backbone (`report` · `policy [lint]` · `apply` · `config` · `recs` ·
> `profile` · `desired` · `msg` · `agent`) are all in place, alongside the
> enterprise control-plane server (`cmd/tokenomicsd`). Recommendation **install
> actions are placeholders** (descriptive text only) — real install/enable is a
> later phase (see [Out of scope](#out-of-scope)).

## Build & run

```sh
go build -o tokenomics ./cmd/tokenomics   # single static binary
./tokenomics --version                     # version
./tokenomics --help                        # full flag list
./tokenomics                               # render the dashboard (auto fullscreen/inline)
./tokenomics --json                        # headless: print the snapshot JSON contract
./tokenomics report --json                 # headless: same snapshot, as a subcommand
./tokenomics policy --policy tokenomic_choices.yml   # headless: tool-policy central report
```

Requires Go 1.26+. `go vet ./...` and `go test ./...` are green.

**Platform:** Unix (macOS / Linux) is supported and tested. Windows is unverified —
the `--dev` auto-reload re-execs the rebuilt binary with `syscall.Exec`, which is
Unix-only; the rest of the tool is portable Go, but the dev-reload path won't build
or run on Windows as-is.

## Quality gates

`make ci` is the single merge gate — every check below must be green before a change
lands (each is also runnable standalone; run `make help` for the full list):

| Gate | `make` target | What it enforces |
| --- | --- | --- |
| **Vet** | `vet` | `go vet ./...` — suspicious constructs. |
| **Lint** | `lint` | `golangci-lint` + gofumpt formatting; the write-primitive guard (config writes only via `safeio`). |
| **Test** | `test` | `go test ./...` — unit/contract suites, incl. the arch layering invariant, the SPA gates, the man-page drift check, and the version↔RELEASE_NOTES parity guard. |
| **Race** | `race` | `go test -race` on the concurrency-bearing packages. |
| **Coverage** | `cover-check` | Tier-1 per-package floors + a 1.0pp ratchet (coverage never regresses). |
| **Benchmarks** | `bench-check` | Latency budgets for the hot paths (assemble, ingest, headless). |
| **Fuzz smoke** | `fuzz-smoke` | Short fuzz run over the parsers/decoders — must find zero crashers. |
| **Goldens** | `golden` | Byte-deterministic snapshot/render goldens (regen via the package's documented flag/env). |
| **Supply chain** | `vuln` / `dep-allowlist` / `sbom` | `govulncheck`, the reviewed dependency allowlist, and a CycloneDX SBOM. |
| **Reproducibility** | `repro` / `repro-build` | Byte-identical rebuilds (`-trimpath`, `CGO_ENABLED=0`). |
| **Leak / sweep** | `leak` / `sweep-check` | Goroutine-leak delta = 0; no stray junk build artifacts get tracked. |

Segregated (not in `make ci`): `make test-pty` (serialized terminal-interaction
suite), `make man` / `make man-check` (regenerate + drift-check `man/tokenomics.1`
from the CLI flag registry), and `make release-check` (the release discipline gate —
asserts `internal/version/version.go` and the newest `RELEASE_NOTES.md` entry advanced
together; `scripts/release.sh` never edits either file). `make release` cuts a full
reproducible, checksummed, tagged release behind a green `make ci`.

## Run modes

One binary, three surfaces — all consuming the exact same core value
(`snapshot.Snapshot`):

| Mode | How to invoke | What it does |
| --- | --- | --- |
| **Fullscreen** (alt-screen) | `tokenomics --tui`, or auto on an interactive TTY | Interactive dashboard on the alt-screen (restores the terminal on quit). Menus, compare, settings, watch mode. |
| **Inline** (scrolling) | `tokenomics --inline`, or auto on a short/interactive TTY | The same interactive UI in the normal scrollback buffer (no alt-screen). |
| **Headless / static** | `tokenomics --json`, `tokenomics report`, `tokenomics policy`, or **any** piped/non-TTY run | Non-interactive: prints once and exits `0`. Never prompts, never launches the questionnaire or TUI. Safe under a pipe or closed stdin. |

`--tui` and `--inline` are mutually exclusive (→ exit `2`). With no mode flag the
tool auto-selects: a non-interactive stdout (pipe/file) prints the static
dashboard; an interactive TTY gets fullscreen or inline by terminal height.

Interactive extras: `--watch` (live refresh; `w` toggles), `--dev` (auto-reload
re-exec when the binary is rebuilt — **on by default** in the feel-test phase;
`--dev=false` or `ctrl+r` disables), `--font NAME`, `--dynamic-colors`,
`--reconfigure`/`--init` (re-run the setup), `--author` (author a local
recommendation; also `a` in the recs menu). Press `?` in the UI for keybindings.

### Headless backbone

A non-interactive verb surface for automation / enterprise consumption, all
dispatched **before** any flag/TTY logic (see `tokenomics <verb> --help` and
`man tokenomics` for full detail). Every verb is pipe-safe: it never
prompts, never opens the TUI, and never prints a secret value.

| Command | Emits / does |
| --- | --- |
| `tokenomics report [--json] [--provider native\|ccusage]` | the full snapshot as JSON (identical to `tokenomics --json`) |
| `tokenomics policy [--policy PATH] [--provider …]` | a **central-report** payload: per-tool desired/present/compliant status from `tokenomic_choices.yml`, plus summary, headline economics, and a deferred-upload stub |
| `tokenomics policy lint [--policy PATH]` | schema-lints the policy file (exit `0` valid / `3` invalid) |
| `tokenomics apply [--policy PATH \| --from-cache] [--dry-run] [--json]` | reconciles the machine to a desired policy; exit code reflects the outcome (7-code ladder below) |
| `tokenomics config get\|set\|list\|keys\|path …` | read/write the effective economics table (atomic, `0600`) |
| `tokenomics recs [list\|order\|move\|reset\|path] …` | inspect/reorder the recommendations **display order** (purely presentational) |
| `tokenomics recs set <id> <not-installed\|available\|active\|auto>` | override a rec's status (writes the same `rec_overrides.json` the TUI cycle key does; `auto` clears the override, reverting to detection) |
| `tokenomics recs status [--json] [--provider …]` | each rec's detected vs. effective status + provenance (folds overrides over detection) |
| `tokenomics recs add --title T --multiplier M […]` | author a new local rec headlessly (the CLI twin of `--author` / the recs-menu `a` key) |
| `tokenomics profile get\|set\|list\|keys\|path …` | read/write the questionnaire profile + UI preferences |
| `tokenomics desired author\|diff\|dry-run …` | admin-side DesiredState authoring, structured diff, and reconcile preview |
| `tokenomics msg inbox\|send\|read\|consent\|suggest\|share\|import\|chat\|friends …` | the local messaging store (threads, dev↔dev chat/friends, rec/config shares) |
| `tokenomics agent consent\|report\|sync\|verify-release …` | device-side consent state, consent-filtered outbound report, signed-DesiredState pull, and release-pointer verification |

**General exit codes:** `0` success · `2` bad flag / unknown subcommand · `1`
config error or a missing/unreadable/invalid input file.

**`apply` exit ladder** (7 outcomes, precedence **2 > 1 > 3 > 6 > 4 > 5 > 0**):

| Code | Meaning |
| --- | --- |
| `0` | converged — machine already matches the desired policy |
| `1` | internal error |
| `2` | usage error (bad flag / mutually-exclusive `--policy` + `--from-cache`) |
| `3` | policy failure |
| `4` | drift — desired ≠ detected |
| `5` | converged-from-cache (advisory) |
| `6` | sensitivity violation |

### Enterprise control plane (`cmd/tokenomicsd`)

A separate server binary (`go build ./cmd/tokenomicsd`) hosts the enterprise
control plane over TLS 1.3: an OIDC-cookie admin plane and an mTLS agent plane,
an embedded admin SPA (Preact + signals, strict CSP), and an encrypted-at-rest
messages store. It is **not** built by `make build` (which builds only the CLI).
See `scripts/dev-enterprise.sh` for the local dev loop.

## Architecture: a UI-agnostic core behind a frontend seam

This is the **core-vs-frontend-candidate** architecture: a single UI-agnostic
core produces one typed value, and each renderer (the Charm TUI, the headless
JSON) is just one *candidate frontend* consuming it. The design principle is
**do the recommended thing now, but stay generic so alternatives are swappable
candidates**. Concretely, the core engine never
imports presentation code; presentation depends on the core, never the reverse
(enforced by a test in `internal/core/arch`).

```
                      ┌──────────────────────────────┐
                      │   internal/core (UI-agnostic) │
   data sources  ───► │  config · registry · providers│ ───►  snapshot.Snapshot
   (~/.claude, …)     │  economics · detect · engine  │       (one typed value,
                      │  data · profile · safeio      │        JSON-serializable)
                      └──────────────────────────────┘
                                     │
             ┌───────────────────────┴────────────────────────┐
             ▼                                                  ▼
     internal/tui (Charm v2)                    cmd/tokenomics report / --json
     frontend-candidate #1                      headless JSON contract + policy
             │                                                  │
       (Node+Ink, Python+Textual = documented future candidates,
        consuming the SAME snapshot/JSON contract — not built this mission)
```

### Package layout

| Package | Role | Imports presentation? |
| --- | --- | --- |
| `internal/core/snapshot` | the single typed `Snapshot` value (the core→frontend contract) | **never** |
| `internal/core/config` | editable, effective-dated economics table + date-aware cost | never |
| `internal/core/registry` | `HarnessProvider` / `DataProvider` interfaces + catalog registry (open-closed) | never |
| `internal/core/providers` | Claude/Codex harness providers, native/ccusage data providers, default catalog | never |
| `internal/core/data` | native usage-log parsers (Claude + Codex) + aggregation | never |
| `internal/core/detect` | harness/tool/auth/plan/method detection (injectable sources) | never |
| `internal/core/economics` | cost math, windows, savings, ranking, and the compounding tokenomics multiplier | never |
| `internal/core/profile` | first-run questionnaire profile (persisted under the tool's config dir) | never |
| `internal/core/policy` | headless desired-vs-detected tool-policy central report | never |
| `internal/core/safeio` | read-only harness reads; tool writes scoped to its own config dir | never |
| `internal/core/engine` | assembles the one `Snapshot` from the core sub-engines | never |
| `internal/core/arch` | test that enforces "core has zero presentation imports" | never |
| `internal/tui` | Charm v2 renderer — **frontend-candidate #1** | yes (only here) |
| `cmd/tokenomics` | entrypoint + flags + headless subcommands; picks a frontend | — |

### The frontend-candidate seam & the JSON contract

The Charm TUI is **one frontend behind a clear seam**. Both the TUI and the
headless entrypoints consume exactly one value — `snapshot.Snapshot` — and the
core produces it without knowing which frontend will render it.

**The JSON contract is the stable interface an alternate frontend reads.** Run
`tokenomics --json` (or `tokenomics report`) to get it. Its top-level shape (see
`internal/core/snapshot/snapshot.go` for the typed source of truth):

```jsonc
{
  "schema_version": "1",          // bump when the shape changes
  "generated_at": "2026-07-01T12:30:00Z",
  "system":   { "os", "arch", "hostname", "tool_version", "go_version" },
  "harnesses": [ { "name", "present", "version", "plan", "auth_mode",
                   "models": [...], "totals", "cost_usd" } ],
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
so the output is diff-stable and round-trips (`Snapshot.JSON` ⇄ `snapshot.Parse`).

## Data providers (native + ccusage)

Usage comes from a `registry.DataProvider`. Two ship today; pick with
`--provider`:

- **`native`** (default) — parses the harness logs directly with the Go stdlib,
  no external dependency. Claude: `~/.claude/projects/**/*.jsonl` (sums
  turn-level `message.usage` on `assistant` records only, dedupes on
  `requestId`/`uuid`, and never adds `iterations[]` — which would double-count).
  Codex: `~/.codex/sessions/**/rollout-*.jsonl` (takes the **last** cumulative
  `token_count` per session, not a sum, and excludes backup dirs like
  `sessions copy update` / `sessions_backup_*`). This is the reliable default and
  works with no network.
- **`ccusage`** — an optional alternate that shells out to `npx ccusage@latest …`.
  If ccusage is absent or fails, the tool falls back to `native` (never crashes).

An unknown `--provider` value also falls back to `native`.

## Configuration files

All tunable numbers live in **data**, not code. The tool reads embedded defaults
and lets you override each file in its own config dir
(`$XDG_CONFIG_HOME/tokenomics/`, default `~/.config/tokenomics/`). The tool
**only ever writes under this dir** — never under `~/.claude`, `~/.codex`, or
cship config (see [Honesty & safety](#honesty--safety-invariants)).

| File | Purpose |
| --- | --- |
| `economics.json` | per-model prices, modifiers, plan costs, **rating weights & thresholds**, tokenizer ratio, provenance (embedded default in `internal/core/config/economics.json`) |
| `catalog.json` | user recommendations merged into the built-in catalog (embedded default in `internal/core/providers/catalog.go`) |
| `profile.json` | first-run questionnaire answers + UI preferences (written by the tool) |
| `tokenomic_choices.yml` | the headless desired-tool **policy** (read by `tokenomics policy`; see below) |

### Editing prices & weights (`economics.json`)

Copy the embedded default to `~/.config/tokenomics/economics.json` and edit it;
the tool prefers your file and falls back to the embedded default if it's absent
(a malformed file degrades to the default, it never crashes).

- **Prices** live under `models[].prices[]`, each with an `effective` date and
  `input_per_mtok` / `output_per_mtok` / `cache_read_per_mtok` (+ cache-write
  tiers). Cost lookup is **date-aware**: a usage record is priced with the rate
  effective at its timestamp (e.g. Sonnet 5 intro 2/10 until 2026-08-31, then
  3/15 from 2026-09-01). No pricing magic numbers live in the cost logic — it
  reads the table.
- **Modifiers**: `batch` (−50%), `data_residency_us` (×1.1), `fast_mode`.
- **Rating**: `rating_weights` (cache-hit 30 · model right-size 20 ·
  context/compaction hygiene 20 · batch 15 · plan-utilization 15) and
  `rating_thresholds` (score→grade). Change a weight → the 0–100 score and A–F
  grade recompute from it.
- Also: `plans` (plan $ costs), `tokenizer_ratio`, and `compaction_savings_fraction`.

### Editing recommendations (`catalog.json`)

The recommendation catalog is data too. Drop a JSON array of recommendation
entries at `~/.config/tokenomics/catalog.json`; each is **merged (upsert-by-id)**
into the built-in catalog. An entry carries a token multiplier, cost multiplier,
and an action-options list, so the compounding score engine and the menus pick it
up **with no code change**. You can also author one interactively with
`tokenomics --author` (or `a` in the recs menu).

### Headless tool policy (`tokenomic_choices.yml`)

An admin declares which recommendations developers *should* have; `tokenomics
policy` reports, per tool, whether it is desired, actually present on the machine,
and therefore compliant. A ready-to-copy sample is
[`tokenomic_choices.example.yml`](tokenomic_choices.example.yml):

```yaml
version: 1
organization: "Acme Engineering"
tools:
  - id: cship              # a recommendation id from `tokenomics report --json` → .catalog[].id
  - id: plan-arbitrage
  - id: auto-compaction
    note: "recommended for long sessions"
  - id: caveman
    desired: false         # explicitly opted out — reported but not required
```

`tokenomics policy` resolves the file from `--policy PATH`, then `./tokenomic_choices.yml`,
then `~/.config/tokenomics/tokenomic_choices.yml`. It emits a central-report JSON
payload suitable for a collector. **Reporting only this phase** — nothing is
installed, enforced, or uploaded (the report's `upload` field is a `deferred`
stub). The file and the report must never contain secrets — only tool ids and
labels.

## Extending the tool (open-closed)

Adding a harness, data source, recommendation, or frontend is registration, not
surgery. The `internal/core/arch` test guarantees none of these can pull a
presentation dependency into the core.

- **Add a harness** — implement `registry.HarnessProvider` and register it in
  `providers.DefaultHarnesses()`. Existing providers are untouched. (Claude +
  Codex registered today.)
- **Add a data provider** — implement `registry.DataProvider` and register it in
  `providers.DefaultData()`. (native = reliable default; ccusage = optional
  alternate.)
- **Add a recommendation** — add a `registry.Recommendation` row (it carries
  token/cost multipliers and an action-options list) to
  `providers.defaultRecommendations()`, or drop one in `catalog.json` at runtime.
- **Add a frontend candidate** — read the JSON from `tokenomics --json` /
  `tokenomics report` (or, in-process for a Go frontend, call `engine.Assemble`
  and consume the returned `snapshot.Snapshot`), then render it however you like
  (Node+Ink, Python+Textual, a web page). Nothing in the core changes; you depend
  only on the `schema_version`-tagged contract. (Alternate frontends are **out of
  scope** this mission — only the seam + this documentation are delivered.)

## Honesty & safety invariants

- Economic figures are **computed or configurable estimates with caveats** — no
  fabricated savings, no hardcoded "40×/$8000"; the plan-subsidy multiplier is
  computed live from real usage.
- Harness data (`~/.claude`, `~/.codex`, cship binary/config) is **read-only**.
  The tool's own writes go only under its config dir (`~/.config/tokenomics/`),
  enforced by `safeio`. This is validated across every flow (dashboard,
  questionnaire, menu + detail, headless) by a safety test that fingerprints the
  harness dirs before/after.
- **No secret/credential values** are ever printed or logged — including in the
  headless JSON. Credential/keychain reads happen only at runtime under user
  consent and degrade to "unknown" if unavailable.

## Out of scope

Real install/enable/setup of recommendations (text placeholders only — a later
phase); real policy enforcement / central upload (the headless `upload` is a
deferred stub); harnesses beyond Claude + Codex (kept addable); Node+Ink /
Python+Textual frontends (documented candidates only).

## License

Tokenomics is **open-core** — see [LICENSING.md](LICENSING.md) for the exact map:

- **Core** (CLI, TUI, engine — everything in the `tokenomics` binary):
  [Apache-2.0](LICENSE).
- **Enterprise** (`tokenomicsd` control plane, admin store, admin SPA):
  [Business Source License 1.1](LICENSE-ENTERPRISE) — free for non-production
  use; production use requires a commercial license (<agibingo@gmail.com>).
  Each version converts to Apache-2.0 on its Change Date.
