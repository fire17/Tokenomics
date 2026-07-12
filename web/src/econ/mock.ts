// The REAL economic mock — a defensible, honest, typed data layer that lets the
// redesigned enterprise console render real-feeling economics before the engine's
// per-user snapshot is wired to the SPA. It is NOT fabricated-as-real: every number
// is DERIVED from the shipped catalog (internal/core/providers/catalog.go) and the
// decomposition research (docs/multiplier-reresearch.md, docs/multiplier-rationale.md),
// and every method is marked provenance 'assumed' | 'vendor-claimed' — never 'measured'
// (INV-calc confirmed all 20 catalog seeds are ESTIMATES, none per-user measured yet).
//
// This mirrors the client econ model (web/src/econ/model.ts) — it produces Section[]
// and Method[] the master `evaluate()` consumes. Read that file first; the band
// semantics (proven = largest r = least savings; optimistic = smallest r) are load-
// bearing here.
//
// HONESTY MAP (how a catalog rec becomes a sectioned Method):
//   • prose "share"  → which Section(s) the method touches
//   • prose reduction → the remaining-fraction r WITHIN that section (r = 1 − reduction)
//   • conservative / recommended / generous  → proven / realistic / optimistic band
//   • Confidence + Source  → provenance ('vendor-claimed' when it leans on a vendor
//     headline benchmark; 'assumed' when the whole-session figure is our own model)
//   • price levers (plan/model-routing/codex) → plane 'price'; value-per-$ levers
//     (zenith, codex "double task horizon") → a quality Band (q ≥ 1).
//
// Each Method carries a trailing comment: the doc line it is grounded in, and the
// resulting whole-bar realistic multiplier vs the catalog's headline (they diverge
// where the catalog number is a per-work or per-turn-accumulation figure the static
// sectioned bar cannot reproduce — flagged inline, never hidden).

import {
  type Section, type Method, type Band,
  bandFromPct, bandFromMult, qualityBand, identityBand, evaluate,
} from './model.js';

// ---- section ids (stable keys shared with mockapi timeseries) -----------------

export const SECTION_IDS = {
  grepfind: 'grepfind',
  filereads: 'filereads',
  codegen: 'codegen',
  reasoning: 'reasoning',
  toolcalls: 'toolcalls',
  overhead: 'overhead',
} as const;

const S = SECTION_IDS;

// ---- (a) the defensible population-average Platonic Context Bar ----------------
//
// Weights are DOLLAR-share of a coding-heavy agentic session (the frame every doc
// derivation uses: cache-read 0.1×, input 1.25×, output 5× — so output-priced tokens
// dominate dollars even though cache-reads dominate volume). They sum to 1. Each is a
// population default; per-user background analysis or a manual drag re-weights them.
export const defaultSections: Section[] = [
  // Tool-search / locate loop: grep/find/where-is-defined + symbol/caller lookups.
  // reresearch.md:88 puts semble's conservative locate slice at 17%; :153 puts
  // codebase-memory's structural-nav slice at 12–35%. Pure locate (before the reads
  // it triggers, counted under filereads) ≈ 0.18.
  { id: S.grepfind, label: 'Tool search (grep / find / locate)', weight: 0.18 },
  // File-reads: read-to-edit source + the orientation reads a locate triggers.
  // reresearch.md:177 deepwiki orientation slice 8–27%; :113 headroom's slice
  // explicitly includes file-reads re-read every turn (0.1× cache tax). ≈ 0.17.
  { id: S.filereads, label: 'File reads (read-to-edit + orient)', weight: 0.17 },
  // Code-gen / output: the model's emitted code + prose, priced 5×. reresearch.md:18
  // pins total OUTPUT at ≈32% of dollars; split here into the code/prose slice (0.22)
  // and thinking (below). This is the slice ponytail/caveman touch.
  { id: S.codegen, label: 'Code-gen / output', weight: 0.22 },
  // Reasoning / thinking: output-priced thinking tokens. reresearch.md:49 notes these
  // are a LARGE share of the expensive output tokens for a high/xhigh coding agent and
  // are UNCOMPRESSIBLE by prose tools (caveman leaves them untouched). ≈ 0.13.
  { id: S.reasoning, label: 'Reasoning / thinking', weight: 0.13 },
  // MCP / tool-calls: tool-call outputs + test/build/MCP logs re-read across turns.
  // reresearch.md:113,124 is headroom's core slice (log/tool-output). ≈ 0.20.
  { id: S.toolcalls, label: 'MCP / tool-call output + logs', weight: 0.20 },
  // System / overhead: system prompt + tool definitions, re-read every single turn
  // (fixed floor). The residual that no single lever removes. ≈ 0.10.
  { id: S.overhead, label: 'System prompt / overhead', weight: 0.10 },
];
// Σ weight = 0.18 + 0.17 + 0.22 + 0.13 + 0.20 + 0.10 = 1.00 (asserted by the bun check).

// ---- small builders ------------------------------------------------------------

/** Apply one band to every section (a uniform whole-bar lever, e.g. a price change). */
const wholeBar = (b: Band): Record<string, Band> => ({
  [S.grepfind]: b, [S.filereads]: b, [S.codegen]: b,
  [S.reasoning]: b, [S.toolcalls]: b, [S.overhead]: b,
});

// ---- (b) the 20 built-in recommendations, mapped to the sectioned schema -------
//
// Order mirrors catalog.go. Every entry is provenance 'assumed' | 'vendor-claimed'
// (none 'measured'). The trailing comment cites the grounding doc line and states the
// whole-bar realistic multiplier this Method yields under `evaluate(defaultSections,…)`
// next to the catalog headline, flagging any honest divergence.
export const catalogMethods: Method[] = [
  // 0shot-distilation — catalog ×2.0 is itself an explicit MOCK placeholder
  // (catalog.go:81-92: "every value here … is a MOCK placeholder"). Rendered as a
  // modest whole-bar lever purely so the preview has something to show; NOT a real
  // decomposition. provenance 'assumed'; the UI must badge it "mock".
  {
    id: '0shot-distilation', label: 'Auto-0Shot-Distilation (mock)',
    plane: 'consumption', provenance: 'assumed',
    bySection: { [S.reasoning]: bandFromMult(1.3, 1.6, 2.0), [S.codegen]: bandFromMult(1.2, 1.4, 1.8) },
  }, // doc: catalog.go:85 (mock placeholder). ~whole-bar realistic ×1.11 — a mock; catalog ×2.0 is a placeholder, not a slice figure.

  // plan-arbitrage — PRICE plane, whole bar. catalog.go:97-99: ×40 is the Max-$200
  // UPPER-BOUND anchor, "computed live … defensible only as an upper bound — never a
  // hardcoded 40× claim." So we map ×40 to the OPTIMISTIC edge and keep realistic
  // honestly below it. r = 1/mult applied uniformly (a uniform price change factors out
  // cleanly per model.ts:120).
  {
    id: 'plan-arbitrage', label: 'Plan arbitrage (subsidized Max plan)',
    plane: 'price', provenance: 'assumed',
    bySection: wholeBar(bandFromMult(8, 25, 40)),
  }, // doc: catalog.go:98. whole-bar realistic ×25, optimistic ×40 (the catalog anchor). Honest: catalog's own Rationale forbids treating ×40 as a fixed claim.

  // codex-utilization — PRICE plane on the routable heavy-work slice (reasoning +
  // code-gen) + a QUALITY band ("double the task horizon at the same token count",
  // catalog.go:117). catalog ×3.36 is the PER-WORK price ratio (1/(0.87×0.77×0.44));
  // diluted across the ~35% routable slice it becomes the honest whole-bar figure —
  // exactly the claude-codex-deferral ×1.3 the docs derive (rationale.md:101).
  {
    id: 'codex-utilization', label: 'Codex utilization (efficient workhorse)',
    plane: 'price', provenance: 'assumed',
    bySection: { [S.reasoning]: bandFromMult(1.8, 3.0, 3.36), [S.codegen]: bandFromMult(1.5, 2.5, 3.36) },
    quality: qualityBand(1.15, 1.4, 2.0),
  }, // doc: catalog.go:111 (×3.36 per-work) + rationale.md:101 (slice-diluted ×1.3). ~whole-bar realistic ×1.34 (consumption) × q1.4 = E≈1.88. Honest: ×3.36 is per-work, not whole-session.

  // auto-compaction — consumption, on the accumulating re-read context (file-reads +
  // tool/log output + reasoning + overhead). catalog ×3.67 (55/15, catalog.go:124) is a
  // TURN-ACCUMULATION figure the static bar cannot reproduce (it would need ~73% of the
  // bar cut ~100%); we map its per-snapshot effect and flag the divergence.
  {
    id: 'auto-compaction', label: 'Auto-compaction / context hygiene',
    plane: 'consumption', provenance: 'assumed',
    bySection: {
      [S.filereads]: bandFromPct(0.35, 0.50, 0.65),
      [S.toolcalls]: bandFromPct(0.35, 0.50, 0.65),
      [S.reasoning]: bandFromPct(0.20, 0.35, 0.50),
      [S.overhead]: bandFromPct(0.10, 0.20, 0.30),
    },
  }, // doc: catalog.go:124. ~whole-bar realistic ×1.42. Divergence: catalog ×3.67 is turn-accumulation, not a bar-slice cut — the static snapshot honestly shows less.

  // nexus — consumption, ENABLER of reliable compaction (catalog.go:137). Same sections
  // as auto-compaction but a small standalone effect (scored ~×1.10 to avoid double-
  // counting the compaction lever).
  {
    id: 'nexus', label: 'Nexus (async session control plane)',
    plane: 'consumption', provenance: 'assumed',
    bySection: {
      [S.filereads]: bandFromPct(0.03, 0.06, 0.12),
      [S.toolcalls]: bandFromPct(0.03, 0.06, 0.12),
      [S.reasoning]: bandFromPct(0.02, 0.05, 0.10),
    },
  }, // doc: catalog.go:137. ~whole-bar realistic ×1.03–1.05 (catalog ×1.10, mostly enabler value not direct token cut).

  // choreo — consumption, observability/DX. catalog.go:150: "changes no tokens
  // directly"; only indirect saving is catching a runaway subagent early → a sliver of
  // avoided wasted output. Near-inert.
  {
    id: 'choreo', label: 'Choreo (live swarm viewer)',
    plane: 'consumption', provenance: 'assumed',
    bySection: { [S.codegen]: bandFromPct(0.005, 0.015, 0.04) },
  }, // doc: catalog.go:150. ~whole-bar realistic ×1.003 (catalog ×1.02, negligible/indirect).

  // cship — consumption, a whole-bar BEHAVIORAL nudge (catalog.go:163: live cost/context
  // awareness trims wasteful behavior ~10%). Small uniform reduction. High confidence
  // that it's PRESENT, but the saving itself is a qualitative estimate → 'assumed'.
  {
    id: 'cship', label: 'cship statusline (live cost visibility)',
    plane: 'consumption', provenance: 'assumed',
    bySection: wholeBar(bandFromPct(0.04, 0.09, 0.15)),
  }, // doc: catalog.go:163. ~whole-bar realistic ×1.10 (matches catalog ×1.10).

  // ponytail — consumption, code-gen/output only. reresearch.md:20 defensible reduction
  // conservative 0.40 / recommended 0.50 / generous 0.70 on the code-output slice; the
  // marketing 47–77% was retracted (reresearch.md:10). Applied to the code-gen section
  // (weight ≈ ponytail's derived 0.20 slice) reproduces catalog ×1.12.
  {
    id: 'ponytail', label: 'ponytail (leaner code output)',
    plane: 'consumption', provenance: 'assumed',
    bySection: { [S.codegen]: bandFromPct(0.40, 0.50, 0.70) },
  }, // doc: reresearch.md:20 + catalog.go:176. ~whole-bar realistic ×1.12 (matches catalog ×1.12).

  // caveman — consumption, code-gen/output PROSE sub-slice only. reresearch.md:51-53:
  // effective section reduction = prose-fraction (~0.30) × per-prose reduction
  // (0.35/0.45/0.62); thinking (own section) untouched. Nets a small effect on code-gen.
  {
    id: 'caveman', label: 'caveman (compresses output prose)',
    plane: 'consumption', provenance: 'assumed',
    bySection: { [S.codegen]: bandFromPct(0.10, 0.135, 0.20) },
  }, // doc: reresearch.md:51 + catalog.go:189. ~whole-bar realistic ×1.03 (matches catalog ×1.04; lowest-leverage output tool on coding-heavy work).

  // semble — consumption, grep/find (locate) + file-reads (the orient-reads a locate
  // triggers, reresearch.md:88). Per-lookup ~90% drop (a conservative floor below
  // semble's own 98% vendor benchmark). reresearch bands cons 0.60 / rec 0.80 / gen 0.90
  // on the locate slice. Leans on a vendor headline → 'vendor-claimed'.
  {
    id: 'semble', label: 'Semble (semantic code search)',
    plane: 'consumption', provenance: 'vendor-claimed',
    bySection: {
      [S.grepfind]: bandFromPct(0.60, 0.80, 0.90),
      [S.filereads]: bandFromPct(0.30, 0.60, 0.80),
    },
  }, // doc: reresearch.md:92 + catalog.go:202. ~whole-bar realistic ×1.33 (catalog ×1.37).

  // headroom — consumption, MCP/tool-call output + file-reads (the injected-context
  // firehose re-read every turn, reresearch.md:113). Catalog took the CONSERVATIVE end
  // (×1.16 = 0.27×0.50, rationale.md:77); reresearch's recommended ×1.45 becomes the
  // optimistic edge. Vendor "60–95% fewer tokens" headline → 'vendor-claimed'.
  {
    id: 'headroom', label: 'headroom (reversible context compression)',
    plane: 'consumption', provenance: 'vendor-claimed',
    bySection: {
      [S.toolcalls]: bandFromPct(0.35, 0.50, 0.79),
      [S.filereads]: bandFromPct(0.15, 0.25, 0.50),
    },
  }, // doc: rationale.md:77 (catalog ×1.16) + reresearch.md:123 (recommended ×1.45 → optimistic). ~whole-bar realistic ×1.17.

  // codebase-memory-mcp — consumption, structural navigation (grep/find + file-reads).
  // reresearch.md:157 reproducible ~10× per structural query (not the 99%/120× demo) on
  // a 12–35% nav slice. Vendor benchmark-anchored → 'vendor-claimed'.
  {
    id: 'codebase-memory-mcp', label: 'codebase-memory-mcp (cached code map)',
    plane: 'consumption', provenance: 'vendor-claimed',
    bySection: {
      [S.grepfind]: bandFromPct(0.20, 0.30, 0.50),
      [S.filereads]: bandFromPct(0.10, 0.15, 0.30),
    },
  }, // doc: reresearch.md:157 + catalog.go:228. ~whole-bar realistic ×1.09 (catalog ×1.10).

  // deepwiki-rs — consumption, orientation/discovery (grep/find + file-reads on cold
  // start). reresearch.md:181 slice 8–27% at 50/65/80% reduction, heavily discounted for
  // staleness. Producer 90%+ headline → 'vendor-claimed'.
  {
    id: 'deepwiki-rs', label: 'deepwiki-rs (precomputed repo wiki)',
    plane: 'consumption', provenance: 'vendor-claimed',
    bySection: {
      [S.grepfind]: bandFromPct(0.10, 0.15, 0.30),
      [S.filereads]: bandFromPct(0.05, 0.10, 0.20),
    },
  }, // doc: reresearch.md:181 + catalog.go:241. ~whole-bar realistic ×1.05 (catalog ×1.04).

  // progress-report — consumption, observability. catalog.go:254: "changes no tokens
  // directly"; tiny indirect saving from cutting re-derivation of state on long/hand-off
  // sessions (reasoning + overhead).
  {
    id: 'progress-report', label: 'Progress-report (session dossier)',
    plane: 'consumption', provenance: 'assumed',
    bySection: { [S.reasoning]: bandFromPct(0.01, 0.03, 0.06), [S.overhead]: bandFromPct(0.01, 0.03, 0.06) },
  }, // doc: catalog.go:254. ~whole-bar realistic ×1.007 (catalog ×1.03, negligible/indirect).

  // agent-reach — consumption, web read/search (a tool-call slice) with a modest
  // reduction incl. avoided failed round-trips. catalog.go:267: 1/(1−0.15×0.15).
  {
    id: 'agent-reach', label: 'Agent-Reach (high-quality web search)',
    plane: 'consumption', provenance: 'assumed',
    bySection: { [S.toolcalls]: bandFromPct(0.05, 0.12, 0.25) },
  }, // doc: catalog.go:267. ~whole-bar realistic ×1.02 (catalog ×1.03).

  // no-mistakes-pipeline — consumption, cuts rework (code-gen) but the gate adds its own
  // overhead that partly offsets it (catalog.go:280: 1/((1−0.24×0.35)+0.06)). Net tiny.
  {
    id: 'no-mistakes-pipeline', label: 'no-mistakes pipeline (quality gate)',
    plane: 'consumption', provenance: 'assumed',
    bySection: { [S.codegen]: bandFromPct(0.02, 0.05, 0.10), [S.overhead]: bandFromMult(0.97, 0.98, 1.0) },
  }, // doc: catalog.go:280. ~whole-bar realistic ×1.01 (catalog ×1.02; gate overhead nets most of the rework saving away).

  // babysitter — consumption + a small QUALITY lift. catalog.go:293: catches drift early
  // on long runs (saves rework across code-gen + reasoning) minus per-turn monitor
  // overhead; the drift-catch also modestly improves output quality.
  {
    id: 'babysitter', label: 'Babysitter (turn-by-turn monitor)',
    plane: 'consumption', provenance: 'assumed',
    bySection: { [S.codegen]: bandFromPct(0.05, 0.10, 0.18), [S.reasoning]: bandFromPct(0.03, 0.06, 0.12) },
    quality: qualityBand(1.01, 1.03, 1.08),
  }, // doc: catalog.go:293. ~whole-bar realistic ×1.05 (consumption) (catalog ×1.08; overhead offsets some).

  // zenith — QUALITY plane. catalog.go:306: "does NOT reduce tokens; it deliberately
  // spends MORE (orchestration + validation) in exchange for far higher completion." So
  // r > 1 on reasoning/tool-calls (the overhead it adds) and a quality band q > 1 (the
  // value-per-$ lift that avoids incomplete-work redo). Net E = q/R still a win.
  {
    id: 'zenith', label: 'Zenith harness (verified completion)',
    plane: 'quality', provenance: 'assumed',
    bySection: {
      [S.reasoning]: bandFromMult(0.95, 0.90, 0.85),   // r = 1/mult > 1: spends 5–18% MORE on orchestration
      [S.toolcalls]: bandFromMult(0.95, 0.90, 0.85),
    },
    quality: qualityBand(1.05, 1.15, 1.30),
  }, // doc: catalog.go:306. Spends more (R≈1.05) but q≈1.15 → E = q/R ≈ ×1.10 (catalog ×1.15 as value-per-$). Honest: token-negative, quality-positive.

  // model-auto-select — PRICE plane on the routable slice (reasoning + code-gen), routed
  // off Opus mostly to Sonnet (0.6×) not Haiku. reresearch/rationale.md:100:
  // 1/(1−0.40×0.45)≈1.22 nudged ×1.3. Overlaps codex-utilization / claude-codex-deferral
  // (same routing lever) — the engine suppresses the weaker of a flagged pair.
  {
    id: 'model-auto-select', label: 'Model auto-select (per-task model)',
    plane: 'price', provenance: 'assumed',
    bySection: {
      [S.reasoning]: bandFromMult(1.15, 1.6, 2.2),   // r 0.87 / 0.63 / 0.45 remaining price
      [S.codegen]: bandFromMult(1.15, 1.6, 2.2),
    },
  }, // doc: rationale.md:100 + catalog.go:325. ~whole-bar realistic ×1.20 (catalog ×1.3, range ×1.1–×1.7). Overlap: model-auto-select / codex-utilization / claude-codex-deferral.

  // claude-codex-deferral — PRICE plane on the routable slice; the slice-diluted ×3.36
  // (rationale.md:101: 1/(1−0.35×0.667)≈1.30). Flagged IncompatibleWith
  // ['codex-utilization','model-auto-select'] in catalog.go:341 — same underlying "route
  // to cheaper compute" lever, so it does not compound with them.
  {
    id: 'claude-codex-deferral', label: 'Claude→Codex deferral (cheaper workers)',
    plane: 'price', provenance: 'assumed',
    bySection: {
      [S.reasoning]: bandFromMult(1.4, 2.5, 3.36),   // r 0.71 / 0.40 / 0.30 remaining price on the deferred work
      [S.codegen]: bandFromMult(1.4, 2.5, 3.36),
    },
  }, // doc: rationale.md:101 + catalog.go:338. ~whole-bar realistic ×1.28 (catalog ×1.3). Overlap: see model-auto-select.
];

// Non-compounding routing overlaps — the UI badges these so a user does not naively
// multiply them (mirrors catalog.go IncompatibleWith; the engine keeps only the
// strongest of each pair). Data, so it stays editable without a code change.
export const overlapPairs: Array<[string, string]> = [
  ['claude-codex-deferral', 'codex-utilization'],
  ['claude-codex-deferral', 'model-auto-select'],
  ['model-auto-select', 'codex-utilization'],
];

/** Look up a catalog Method by id (identity band if unknown — never throws). */
export function methodById(id: string): Method {
  return catalogMethods.find((m) => m.id === id)
    ?? { id, label: id, plane: 'consumption', provenance: 'assumed', bySection: { all: identityBand() } };
}

/** Convenience: realistic whole-bar effective-efficiency of one method over the
 *  default bar (what the console shows as a rec's headline preview number). */
export function previewEffective(id: string): number {
  return evaluate(defaultSections, [methodById(id)], 'realistic').effectiveEfficiency;
}
