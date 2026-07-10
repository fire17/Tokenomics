<div align="center">

<img src="assets/banner.svg" alt="Tokenomics — maximize your AI-harness token economics, honestly." width="100%">

<p>

[![release](https://img.shields.io/github/v/release/fire17/Tokenomics?include_prereleases&color=e8b84a&label=release)](https://github.com/fire17/Tokenomics/releases)
[![Go 1.26](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)](go.mod)
[![core: Apache-2.0](https://img.shields.io/badge/core-Apache--2.0-blue)](LICENSE)
[![enterprise: BUSL-1.1](https://img.shields.io/badge/enterprise-BUSL--1.1-8a2be2)](LICENSE-ENTERPRISE)
[![merge gate: 13 checks](https://img.shields.io/badge/merge%20gate-13%20checks-2ea043)](#the-13-gate-merge-battery)
[![Stars](https://img.shields.io/github/stars/fire17/Tokenomics?style=social)](https://github.com/fire17/Tokenomics/stargazers)

[![CI](https://github.com/fire17/Tokenomics/actions/workflows/ci.yml/badge.svg)](https://github.com/fire17/Tokenomics/actions/workflows/ci.yml)

</p>

<i>Diagnose and maximize the token economics of your AI coding harness — and never show you a number it could have made up.</i>

**[The fact that should stop you](#the-part-that-should-stop-you)** ·
**[Quickstart](#quickstart)** ·
**[What it recommends](#what-it-recommends)** ·
**[The 13-gate battery](#the-13-gate-merge-battery)**

</div>

---

**Tokenomics** is a Go CLI + headless backbone that reads your AI coding harness's real
usage logs (Claude Code, Codex, …), then reports your **usage, cost, savings, a 0–100 /
A–F optimization rating, and a compounding tokenomics multiplier** — and walks you toward
concrete improvements from a recommendations catalog. It ships as a single static binary,
runs with no network, and touches your harness data **read-only**.

The audience is a developer burning tokens who wants to burn fewer. The pitch is not
"trust our savings number" — it's "you can't make our savings number lie."

## The part that should stop you

Every "AI cost optimizer" quotes you a savings figure. Almost all of them are typed into a
slide by a human. **Tokenomics structurally cannot do that.** The percentage next to every
recommendation is not stored, not authored, not editable — it is *derived*, at one line of
code, from that recommendation's multiplier:

- **One derivation, one site.** The saving percent comes only from `CatalogEntry.SavingsPercent()`
  in [`internal/core/snapshot/snapshot.go`](internal/core/snapshot/snapshot.go): `savings = (1 − 1/×) × 100`,
  rounded, and `0` for any multiplier ≤ 1. It is populated in exactly one place —
  [`engine.go`](internal/core/engine/engine.go) — so no frontend, no catalog file, and no
  author can hand-type a different number.
- **Table-tested against the math.** [`snapshot/savings_test.go`](internal/core/snapshot/savings_test.go)
  pins it: ×1.5→33, ×2→50, ×4→75, ×10→90, ×40→98. If the formula drifts, the build fails.
- **The multiplier itself is honest too.** The plan-subsidy multiplier is computed live from
  your real usage — there is no hardcoded "40× / $8000" anywhere. Every economic figure is a
  *computed or configurable estimate with caveats*, and unpriced models are named, not
  silently swallowed (`savings.unpriced_models`).
- **One frozen contract keeps it honest across every surface.** The CLI TUI, the headless
  JSON, and the enterprise server all render the exact same typed value — a
  `snapshot.Snapshot` with a byte-deterministic encoding and a frozen `schema_version` of
  `"1"`. There is no second code path that could report a different number.

> [!IMPORTANT]
> The headline metric of a savings tool is the one number it's most tempted to fudge.
> Here it's a pure function of the multiplier, computed once, guarded by a test — claim
> honesty enforced as a code invariant, not a promise.

## How one value drives three frontends

The core engine is **UI-agnostic**: it produces one typed value and never imports any
presentation code (an AST test in `internal/core/arch` enforces this). Every renderer is
just a candidate frontend consuming the same frozen contract.

```mermaid
flowchart LR
  D["usage logs<br/><i>~/.claude · ~/.codex</i>"] --> E
  subgraph CORE["internal/core (UI-agnostic)"]
    E["engine.Assemble()<br/>config · detect · economics"]
  end
  E --> S["snapshot.Snapshot<br/><b>schema_version 1</b><br/><i>byte-deterministic</i>"]
  S --> TUI["Charm TUI<br/><i>dashboard · recs · compare</i>"]
  S --> HL["headless JSON<br/>report · policy · apply"]
  S --> ENT["tokenomicsd<br/><i>enterprise control plane</i>"]
  style CORE fill:#101a2e,stroke:#e8b84a,color:#f5d67b
  style S fill:#1a1030,stroke:#e8b84a,color:#f5d67b
  style TUI fill:#0b0f1a,stroke:#4f86d6,color:#e6e8f0
  style HL fill:#0b0f1a,stroke:#4f86d6,color:#e6e8f0
  style ENT fill:#0b0f1a,stroke:#8a2be2,color:#e6e8f0
```

## Quickstart

Requires **Go 1.26+** to build from source (or grab a prebuilt archive — no toolchain
needed).

```sh
# Option A — build & install from source (Go 1.26+)
git clone https://github.com/fire17/Tokenomics.git && cd Tokenomics
make install                      # → 'tokenomics' on your PATH (~/go/bin)

# Option B — prebuilt release archive (macOS / Linux / Windows; no Go needed)
#   download from https://github.com/fire17/Tokenomics/releases
#   (Homebrew tap coming — see .goreleaser.yaml)
```

Then:

```sh
tokenomics                        # interactive dashboard (auto fullscreen / inline)
tokenomics report --json          # the headless snapshot contract (schema_version "1")
tokenomics recs list              # every recommendation with its × / savings% / scope
```

Every headless verb is pipe-safe: it prints once, exits, never prompts, never opens the
TUI, and **never prints a secret value**.

> [!NOTE]
> Unix (macOS / Linux) is supported and tested. The `--dev` auto-reload path uses
> `syscall.Exec` (Unix-only); the rest is portable Go, but dev-reload won't build on
> Windows as-is.

## What it recommends

`tokenomics recs list` prints every recommendation with its multiplier, its **derived**
savings percent, and a one-line scope of what the saving applies to. A sample of the
built-in catalog (real output — the `×` and `%` are the catalog's declared estimates, and
the `%` is computed from the `×` by the single formula above):

| Recommendation | × | Savings % | Scope |
| --- | --- | --- | --- |
| `plan-arbitrage` | ×40 | 98% | Saves on model spend (subsidized Max plan) |
| `auto-compaction` | ×3.67 | 73% | Saves on long sessions (compacts context) |
| `codex-utilization` | ×3.36 | 70% | Saves on token-heavy work (defers to Codex) |
| `0shot-distilation` | ×2 | 50% | Saves across all sessions (distills patterns) |
| `choreo` | ×1.02 | 2% | Saves on agent fleets (catches drift early) |

There are **20 built-in recommendations**; `tokenomics recs list` may show more on your
machine, because it also surfaces optimizations it detects locally. Reorder them
(`recs order` / `recs move`), override a status (`recs set`), or author your own
(`recs add`, or `a` in the TUI). The catalog is data — drop a JSON array at
`~/.config/tokenomics/catalog.json` and it's merged in with no code change.

## Run modes

One binary, three surfaces — all consuming the exact same `snapshot.Snapshot`:

| Mode | How to invoke | What it does |
| --- | --- | --- |
| **Fullscreen** (alt-screen) | `tokenomics --tui`, or auto on an interactive TTY | Interactive dashboard on the alt-screen (restores the terminal on quit). Menus, compare, settings, watch mode. |
| **Inline** (scrolling) | `tokenomics --inline`, or auto on a short/interactive TTY | The same interactive UI in the normal scrollback buffer (no alt-screen). |
| **Headless / static** | `tokenomics --json`, `tokenomics report`, `tokenomics policy`, or **any** piped/non-TTY run | Non-interactive: prints once and exits `0`. Never prompts, never launches the questionnaire or TUI. Safe under a pipe or closed stdin. |

`--tui` and `--inline` are mutually exclusive (→ exit `2`). With no mode flag the tool
auto-selects by whether stdout is a TTY and how tall the terminal is. Interactive extras:
`--watch` (live refresh; `w` toggles), `--dev` (auto-reload re-exec when the binary is
rebuilt — **on by default** in the feel-test phase; `--dev=false` or `ctrl+r` disables),
`--font NAME`, `--dynamic-colors`, `--reconfigure`/`--init`, `--author`. Press `?` in the
UI for keybindings.

<details>
<summary><b>The headless backbone — every verb (automation / enterprise surface)</b></summary>

<br/>

A non-interactive verb surface, all dispatched **before** any flag/TTY logic (see
`tokenomics <verb> --help` and `man tokenomics`):

| Command | Emits / does |
| --- | --- |
| `tokenomics report [--json] [--provider native\|ccusage]` | the full snapshot as JSON (identical to `tokenomics --json`) |
| `tokenomics policy [--policy PATH] [--provider …]` | a **central-report** payload: per-tool desired/present/compliant status from `tokenomic_choices.yml`, plus summary, headline economics, and a deferred-upload stub |
| `tokenomics policy lint [--policy PATH]` | schema-lints the policy file (exit `0` valid / `3` invalid) |
| `tokenomics apply [--policy PATH \| --from-cache] [--dry-run] [--execute] [--json]` | reconciles the machine to a desired policy; exit code reflects the outcome (7-code ladder below). Default is report-only (`NoopExecutor`); `--execute` opts in to running the hash-pinned per-tool setup scripts (real mutation, incompatible with `--dry-run`) |
| `tokenomics config get\|set\|list\|keys\|path …` | read/write the effective economics table (atomic, `0600`) |
| `tokenomics recs [list\|order\|move\|reset\|path] …` | inspect/reorder the recommendations **display order** (purely presentational) |
| `tokenomics recs set <id> <not-installed\|available\|active\|auto>` | override a rec's status (writes the same `rec_overrides.json` the TUI cycle key does; `auto` clears the override) |
| `tokenomics recs status [--json] [--provider …]` | each rec's detected vs. effective status + provenance (folds overrides over detection) |
| `tokenomics recs add --title T --multiplier M […]` | author a new local rec headlessly (the CLI twin of `--author`) |
| `tokenomics profile get\|set\|list\|keys\|path …` | read/write the questionnaire profile + UI preferences |
| `tokenomics desired author\|diff\|dry-run …` | admin-side DesiredState authoring, structured diff, and reconcile preview |
| `tokenomics msg inbox\|send\|read\|consent\|suggest\|share\|import\|chat\|friends …` | the local messaging store (threads, dev↔dev chat/friends, rec/config shares) |
| `tokenomics update [--apply] [--json]` | check the public GitHub releases channel for a newer build; with `--apply`, checksum-verify and atomically swap the running binary (never downgrades). Requires a published release for this OS/arch |
| `tokenomics agent enroll\|renew\|run\|sync\|consent\|report\|verify-release …` | device lifecycle: enroll (mTLS), renew the cert before expiry, run the resident loop, signed-DesiredState pull, consent state, consent-filtered outbound report, release-pointer verification |
| `tokenomics agent run --server URL [--interval 5m] [--dry-run] [--once] [--allow-downgrade]` | the **resident device loop**: each tick syncs the signed DesiredState → applies on change → reports → renews the cert, and converges the running binary to the fleet-pinned release pointer (forward-only unless `--allow-downgrade`; every update is ROOT-signature + sha256 verified before swap) |

**General exit codes:** `0` success · `2` bad flag / unknown subcommand · `1` config
error or a missing/unreadable/invalid input file.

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

</details>

## The 13-gate merge battery

`make ci` is the single merge gate — **thirteen** ordered checks, every one green before a
change lands (each also runs standalone; `make help` lists them all):

```
ci: vet lint test race fuzz-smoke golden cover-check bench-check vuln repro sbom leak sweep-check
```

<details>
<summary><b>What each gate enforces</b></summary>

<br/>

| Gate | `make` target | What it enforces |
| --- | --- | --- |
| **Vet** | `vet` | `go vet ./...` — suspicious constructs. |
| **Lint** | `lint` | curated `golangci-lint` + gofumpt formatting; the write-primitive guard (config writes only via `safeio`). |
| **Test** | `test` | `go test ./...` — unit/contract suites, incl. the arch layering invariant, the SPA gates, the man-page drift check, and the version↔RELEASE_NOTES parity guard. |
| **Race** | `race` | `go test -race` on the concurrency-bearing packages. |
| **Fuzz smoke** | `fuzz-smoke` | 10 fuzz targets, 30s each, over the parsers/decoders — must find zero crashers. |
| **Goldens** | `golden` | byte-compare every JSON/wire contract golden (regen via the documented flag/env). |
| **Coverage** | `cover-check` | Tier-1 per-package floors + a 1.0pp ratchet (coverage never regresses). |
| **Benchmarks** | `bench-check` | latency budgets for the hot paths (assemble, ingest, headless). |
| **Vuln** | `vuln` | `govulncheck ./...`. |
| **Reproducibility** | `repro` | two `-trimpath` builds; the content-addressed BuildID must match byte-for-byte. |
| **SBOM** | `sbom` | a CycloneDX software bill of materials. |
| **Leak** | `leak` | goroutine / fd net-delta == 0. |
| **Sweep** | `sweep-check` | no junk build artifacts get tracked. |

Segregated (not in `make ci`): `make test-pty` (serialized terminal-interaction suite),
`make man` / `make man-check` (regenerate + drift-check `man/tokenomics.1` from the CLI flag
registry), `make security` (supply-chain + build gates incl. the reviewed dependency
allowlist), and `make release` / `release-check` (assert `internal/version/version.go` and
the newest `RELEASE_NOTES.md` entry advanced together).

</details>

<details>
<summary><b>Architecture &amp; package layout — the core-vs-frontend seam</b></summary>

<br/>

The core engine never imports presentation code; presentation depends on the core, never
the reverse (enforced by a test in `internal/core/arch`).

| Package | Role | Imports presentation? |
| --- | --- | --- |
| `internal/core/snapshot` | the single typed `Snapshot` value (the core→frontend contract) | **never** |
| `internal/core/config` | editable, effective-dated economics table + date-aware cost | never |
| `internal/core/registry` | `HarnessProvider` / `DataProvider` interfaces + catalog registry (open-closed) | never |
| `internal/core/providers` | Claude/Codex harness providers, native/ccusage data providers, default catalog | never |
| `internal/core/data` | native usage-log parsers (Claude + Codex) + aggregation | never |
| `internal/core/detect` | harness/tool/auth/plan/method detection (injectable sources) | never |
| `internal/core/economics` | cost math, windows, savings, ranking, and the compounding multiplier | never |
| `internal/core/profile` | first-run questionnaire profile (persisted under the tool's config dir) | never |
| `internal/core/policy` | headless desired-vs-detected tool-policy central report | never |
| `internal/core/safeio` | read-only harness reads; tool writes scoped to its own config dir | never |
| `internal/core/engine` | assembles the one `Snapshot` from the core sub-engines | never |
| `internal/core/arch` | test that enforces "core has zero presentation imports" | never |
| `internal/tui` | Charm v2 renderer — **frontend-candidate #1** | yes (only here) |
| `cmd/tokenomics` | entrypoint + flags + headless subcommands; picks a frontend | — |

</details>

<details>
<summary><b>The JSON contract — the stable interface an alternate frontend reads</b></summary>

<br/>

Run `tokenomics --json` (or `tokenomics report`) to get it. Top-level shape (see
[`internal/core/snapshot/snapshot.go`](internal/core/snapshot/snapshot.go) for the typed
source of truth):

```jsonc
{
  "schema_version": "1",          // bump when the shape changes
  "generated_at": "2026-07-01T12:30:00Z",
  "system":   { "os", "arch", "hostname", "tool_version", "go_version" },
  "harnesses": [ { "name", "present", "version", "plan", "auth_mode",
                   "models": [...], "totals", "cost_usd" } ],
  "windows":  { "day", "week", "month", "total" },          // each: { tokens, cost_usd }
  "savings":  { "cache_usd", "plan_subsidy_multiplier", "model_swap_usd",
                "compaction_pct", "total_usd", "unpriced_models": [...], "caveats": [...] },
  "rating":   { "score", "grade", "tokenomics_multiplier", "components": [...] },
  "detection":{ "auth_mode", "plan_confidence", "methods": [...] },
  "catalog":  [ { "id", "title", "category", "present", "token_multiplier",
                  "cost_multiplier", "savings_percent", "scope", "action_options": [...] } ]
}
```

The encoding is **deterministic** (fixed field order, no maps in the snapshot), so the
output is diff-stable and round-trips (`Snapshot.JSON` ⇄ `snapshot.Parse`).

</details>

<details>
<summary><b>Data providers, configuration files &amp; extending the tool</b></summary>

<br/>

**Data providers (native + ccusage).** Usage comes from a `registry.DataProvider`; pick
with `--provider`:

- **`native`** (default) — parses the harness logs directly with the Go stdlib, no external
  dependency. Claude: `~/.claude/projects/**/*.jsonl` (sums turn-level `message.usage` on
  `assistant` records only, dedupes on `requestId`/`uuid`). Codex:
  `~/.codex/sessions/**/rollout-*.jsonl` (takes the **last** cumulative `token_count` per
  session, excludes backup dirs). Works with no network.
- **`ccusage`** — an optional alternate that shells out to `npx ccusage@latest …`; if it's
  absent or fails, the tool falls back to `native` (never crashes). An unknown `--provider`
  value also falls back to `native`.

**Configuration files.** All tunable numbers live in **data**, not code. The tool reads
embedded defaults and lets you override each file in its own config dir
(`$XDG_CONFIG_HOME/tokenomics/`, default `~/.config/tokenomics/`). The tool **only ever
writes under this dir** — never under `~/.claude`, `~/.codex`, or cship config.

| File | Purpose |
| --- | --- |
| `economics.json` | per-model prices (date-aware), modifiers, plan costs, **rating weights & thresholds**, tokenizer ratio, provenance |
| `catalog.json` | user recommendations merged (upsert-by-id) into the built-in catalog |
| `profile.json` | first-run questionnaire answers + UI preferences (written by the tool) |
| `tokenomic_choices.yml` | the headless desired-tool **policy** (see [`tokenomic_choices.example.yml`](tokenomic_choices.example.yml)) |

Cost lookup is **date-aware**: a usage record is priced with the rate effective at its
timestamp — no pricing magic numbers live in the cost logic, it reads the table. `rating`
recomputes from the weights (cache-hit 30 · model right-size 20 · context hygiene 20 ·
batch 15 · plan-utilization 15) and thresholds you set.

**Extending (open-closed).** Adding a harness, data source, recommendation, or frontend is
registration, not surgery — and the `internal/core/arch` test guarantees none of them can
pull a presentation dependency into the core:

- **Add a harness** — implement `registry.HarnessProvider`, register in
  `providers.DefaultHarnesses()`.
- **Add a data provider** — implement `registry.DataProvider`, register in
  `providers.DefaultData()`.
- **Add a recommendation** — add a `registry.Recommendation` row, or drop one in
  `catalog.json` at runtime.
- **Add a frontend candidate** — read the JSON from `tokenomics --json` / `tokenomics
  report` (or call `engine.Assemble` in-process for a Go frontend), then render however you
  like. You depend only on the `schema_version`-tagged contract.

</details>

## Honesty & safety invariants

- Economic figures are **computed or configurable estimates with caveats** — no fabricated
  savings, no hardcoded "40× / $8000"; the plan-subsidy multiplier is computed live from
  real usage, and the savings percent is derived, never hand-typed (see
  [the fact above](#the-part-that-should-stop-you)).
- Harness data (`~/.claude`, `~/.codex`, cship binary/config) is **read-only**. The tool's
  own writes go only under its config dir (`~/.config/tokenomics/`), enforced by `safeio`
  and validated by a safety test that fingerprints the harness dirs before/after.
- **No secret/credential values** are ever printed or logged — including in the headless
  JSON. Credential/keychain reads happen only at runtime under user consent and degrade to
  "unknown" if unavailable.

<details>
<summary><b>Enterprise control plane &amp; what's out of scope</b></summary>

<br/>

The **enterprise control plane** is a separate server binary
(`go build ./cmd/tokenomicsd`) — **not** built by `make build`, which builds only the CLI.
It hosts the control plane over TLS 1.3: an OIDC-cookie admin plane and an mTLS agent
plane, an embedded admin SPA (Preact + signals, strict CSP), and an encrypted-at-rest
messages store. See `scripts/dev-enterprise.sh` for the local dev loop.

**Fleet lifecycle (dev-plane):**

- **Resident agent loop** — `tokenomics agent run` keeps each device converged:
  sync → apply-on-change → report → renew, plus a server-driven binary updater. The
  control plane names a version in `DesiredState.Release`; the loop verifies its ROOT
  signature and pinned sha256, then swaps the binary (forward-only by default). A failed
  update never crashes the loop — it logs, reports, and retries next tick. The loop also
  honors a fleet freeze: a signature-verified, in-window `FreezeRef` in the desired state
  puts the device READ-ONLY (no policy apply, no release convergence — sync/report/renew
  keep running) until the freeze expires or is lifted.
- **Staged deploys** — a ring/wave engine rolls a release `pending → ring0 → … → complete`
  with per-wave dwell and automatic rollback on a failure threshold.
- **Approvals & four-eyes** — an admin approvals inbox with expiry; fleet-wide (target `*`)
  deploy/freeze/org-default mutations require two DISTINCT approvers.
- **Teams & scoping** — a teams lifecycle API; `Principal.CanTarget` scopes an admin's
  mutations to their team (fleet `*` still gates on four-eyes-first).
- **Persistence is OPT-IN** — pass `--store-db PATH` to persist
  devices/consents/reports/approvals/assignments/deploys across restarts (atomic,
  debounced snapshot). Without it the fleet store is **in-memory only** — state is lost on
  restart. `--break-glass` installs a single-use argon2id recovery credential.

**Out of scope (this phase):** real install/enable/setup of recommendations from the SPA
(text placeholders only — though the headless `apply --execute` now runs hash-pinned
per-tool setup scripts as the real-mutation seam); central report upload (the headless
`upload` is a deferred stub); harnesses beyond Claude + Codex (kept addable); Node+Ink /
Python+Textual frontends (documented candidates only, consuming the same JSON contract).

</details>

## License

Tokenomics is **open-core** — see [LICENSING.md](LICENSING.md) for the exact directory map:

- **Core** (CLI, TUI, engine — everything in the `tokenomics` binary):
  [Apache-2.0](LICENSE). Genuinely open source: use it, modify it, ship it commercially.
- **Enterprise** (`tokenomicsd` control plane, admin store, admin SPA):
  [Business Source License 1.1](LICENSE-ENTERPRISE) — free for non-production use;
  production use requires a commercial license (<agibingo@gmail.com>). Each version
  auto-converts to Apache-2.0 on its Change Date (2030-07-07).

## Star it

If a savings tool can't type its own numbers, the honest thing is to let the code prove it
— which is exactly what the star is for. **Star the repo** if you think a token optimizer
should be a code invariant, not a marketing claim; every star is a vote for receipts over
adjectives.

[![Star History Chart](https://api.star-history.com/svg?repos=fire17/Tokenomics&type=Date)](https://star-history.com/#fire17/Tokenomics&Date)

<div align="center">
<sub><i>Tokenomics — the savings number you can't hand-type. Built in the open, verified on every merge.</i></sub>
</div>
