package providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"tokenomics/internal/core/registry"
)

// commonActions are the placeholder action-options every recommendation
// exposes this mission. Selecting any of these shows descriptive text only —
// NO real install/enable happens this mission (AGENTS.md hard rule #3); the
// action-options list is the seam real actions plug into later
// (VAL-MENU-DETAIL-001).
func commonActions() []string {
	return []string{
		"View details",
		"Install, prep & enable (mock)",
		"Mark as active (mock)",
	}
}

// defaultRecommendations is the seed catalog. Entries are pure data carrying
// token/cost multipliers, action options, a one-line Blurb, and a longer
// Placeholder markdown body of vision key points (VAL-MENU-REG-001 seam).
// Multipliers are CONFIGURABLE ESTIMATES (Confidence reflects how well-grounded
// they are), never asserted savings. Rank preserves the biggest-savings-first
// menu order: plan arbitrage → Codex utilization → auto-compaction → no-brainer
// skills → super tools → extended (data-only) entries.
//
// EffectiveMultiplier is THE headline per-recommendation tokenomics multiplier
// (tokens-per-dollar of value, higher is better, baseline ×1) used for display
// AND compounding; Formula/Rationale record its derivation and one-line "why"
// (saved so the user can revisit them). TokenMultiplier/CostMultiplier are kept
// for back-compat and the cost view: a method that "saves 50% of tokens" is a ×2
// TokenMultiplier (2× the tokens for the same cost); CostMultiplier < 1 means
// lower cost. Every entry carries a CALIBRATED EffectiveMultiplier with a real
// Formula + Rationale: plan-arbitrage (×40), codex-utilization (×3.36),
// auto-compaction (×3.67) and cship (×1.10) plus the no-brainer skills, super
// tools and extended entries calibrated from the feel-test research (docs/
// multiplier-rationale.md). model-auto-select and claude-codex-deferral are the
// two low-confidence "PROPOSED" values still pending real calibration.
func defaultRecommendations() []registry.Recommendation {
	return []registry.Recommendation{
		{
			ID: "plan-arbitrage", Title: "Plan arbitrage (subsidized Max plan)",
			Category: "method", Rank: 1,
			EffectiveMultiplier: 40,
			Formula:             "≈ Max-plan API list-price value ÷ prorated subscription, computed live from real usage; ×40 is the Max-$200 upper-bound anchor (~40× / $8000 API value)",
			Rationale:           "Heavy non-sensitive work on a heavily-subsidized Max plan yields far more list-price value than the flat subscription.",
			TokenMultiplier:     1.0, CostMultiplier: 0.1, Confidence: "high",
			Blurb:         "Run heavy non-sensitive work under a subsidized Max plan; live list-price value ≫ the flat subscription.",
			Description:   "Run heavy usage under a subsidized Max plan so list-price value far exceeds the flat subscription. Live multiplier = actual tokens × API list ÷ prorated plan cost.",
			Placeholder:   "Run heavy, **non-sensitive** workloads under a heavily-subsidized Max ($200) plan whose API list-price value can far exceed the flat subscription. The exact multiplier is **computed live** from your real usage (actual tokens × API list ÷ prorated plan cost) — it is defensible only as an upper bound and is **never a hardcoded 40× / $8000** claim.\n\n**Needs a multi-account router** to spread work across accounts so no single account is throttled.\n\n**Caveat:** personal accounts may be **trained on**, so gate this to **non-sensitive work**, monitor account usage, and keep sensitive/enterprise work on API or an enterprise plan.",
			ActionOptions: commonActions(),
		},
		{
			ID: "codex-utilization", Title: "Codex utilization for cheaper/efficient work",
			Category: "method", Rank: 2,
			EffectiveMultiplier: 3.36,
			Formula:             "1 / (BasePriceRatio 0.87 × TokenizerCompression 0.77 × AgenticEfficiency 0.44) = 3.36 — Claude Opus 4.8 ≈ 3.36× the cost of GPT-5.5 for equivalent agentic work",
			Rationale:           "Deferring suitable work to Codex (GPT-5.5) is ~3.36× cheaper for comparable quality (base price × tokenizer compression × agentic efficiency).",
			TokenMultiplier:     1.3, CostMultiplier: 0.5, Confidence: "medium",
			Blurb:         "Defer suitable work to Codex — Claude can spawn a Codex subagent as an efficient workhorse.",
			Description:   "Defer suitable work to Codex (more token-efficient and cheaper than Opus for comparable quality). Cheaper vs Sonnet; efficiency claim is a configurable estimate with caveat.",
			Placeholder:   "Defer suitable work to Codex as an efficient workhorse. **Claude can spawn a Codex subagent**, so even a Claude-first stack can push token-heavy work onto Codex.\n\nCodex is roughly **2× cheaper** and, as a **configurable estimate**, about **2× more token-efficient** for comparable quality — it can reach similar results for fewer tokens, or double the task horizon at the same token count.\n\n**Caveat:** the \"cheaper / more token-efficient / similar performance\" framing is a **low-confidence, caveated estimate** (clearly cheaper vs Sonnet, less so vs Opus). It is configurable and shown with a caveat, not asserted as fact.",
			ActionOptions: commonActions(),
		},
		{
			ID: "auto-compaction", Title: "Auto-compaction / context hygiene",
			Category: "method", Rank: 3,
			EffectiveMultiplier: 3.67,
			Formula:             "1 / (sum(1..5)/sum(1..10)) = 55/15 = 3.67 — context cost stacks each turn; compacting at ~50% removes most of the accumulated per-turn cost on long tasks",
			Rationale:           "Because context re-processing cost accumulates every turn, compacting earlier removes far more than half the total tokens on long-horizon tasks.",
			TokenMultiplier:     1.7, CostMultiplier: 0.6, Confidence: "medium",
			Blurb:         "Auto-compaction at ~50% context keeps long tasks lean; large savings on long-running work.",
			Description:   "Keep context lean (auto-compaction enabled) so fewer tokens are re-sent each turn. Green only when the setting is detectably enabled, else NA — never falsely green.",
			Placeholder:   "Enable **auto-compaction at ~50% context** so long-running tasks re-send far fewer tokens each turn. For long tasks this plausibly saves a large share of cost (computed from real usage, **not asserted** as a fixed \">70%\" claim).\n\nGreen only when the compaction setting is **detectably enabled**; otherwise it shows **NA** (never falsely green).",
			ActionOptions: commonActions(),
		},
		{
			ID: "cship", Title: "cship statusline",
			Category: "skill", Rank: 10,
			EffectiveMultiplier: 1.10,
			Formula:             "qualitative — live cost/context awareness nudges behavior ~10%",
			Rationale:           "Surfacing live cost/usage/context in the statusline makes waste visible, modestly improving behavior.",
			TokenMultiplier:     1.05, CostMultiplier: 0.97, Confidence: "high",
			Blurb:         "Rust Claude Code statusline: live model / usage-limits / cost / context bar.",
			Description:   "Rust Claude Code statusline computing model / usage-limits / cost / context bar — surfaces economics live in the prompt. Detected present on this machine.",
			Placeholder:   "A Rust Claude Code **statusline** that computes model, usage-limits, cost, and a context bar — surfacing token economics live in your prompt so you notice waste as it happens. Detected present on this machine.",
			ActionOptions: commonActions(),
		},
		{
			ID: "ponytail", Title: "ponytail",
			Category: "skill", Rank: 11,
			EffectiveMultiplier: 1.12,
			Formula:             "1/(1−0.20×0.55)≈1.12 — marketing 47–77% cost-cut is a single-shot artifact; real agentic ≈11% on a cache-read-dominated mix",
			Rationale:           "Trims code-output tokens, but total spend is dominated by cheap cache-reads → ~11%.",
			TokenMultiplier:     1.1, CostMultiplier: 0.95, Confidence: "low",
			Blurb:         "No-brainer coding skill (not for testing) that trims routine token overhead.",
			Description:   "No-brainer skill that trims routine token overhead.",
			Placeholder:   "A no-brainer skill for **coding** (but not for testing) that trims routine token overhead. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "caveman", Title: "caveman",
			Category: "skill", Rank: 12,
			EffectiveMultiplier: 1.04,
			Formula:             "1/(1−0.28×0.30×0.45)≈1.04 — output$-share × compressible-prose-share × honest per-prose reduction",
			Rationale:           "Compresses only the compressible-prose sliver of output → ~4%.",
			TokenMultiplier:     1.1, CostMultiplier: 0.95, Confidence: "low",
			Blurb:         "Cuts verbal context without affecting code.",
			Description:   "No-brainer skill that trims routine token overhead.",
			Placeholder:   "A no-brainer skill that **cuts verbal context** (chatter/prose) without affecting the code itself. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "semble", Title: "Semble",
			Category: "skill", Rank: 13,
			EffectiveMultiplier: 1.08,
			Formula:             "1/(1−0.13×0.60)≈1.08 — search/read $-slice × reduction after discounting the strawman 98% headline",
			Rationale:           "98%-fewer-tokens applies only to exploratory search/read (~13% of spend) → ~8%.",
			TokenMultiplier:     1.1, CostMultiplier: 0.95, Confidence: "low",
			Blurb:         "Replaces find/grep with far more token-efficient search tool calls.",
			Description:   "No-brainer skill that trims routine token overhead.",
			Placeholder:   "Replaces `find` and `grep` with a **much more token-efficient search tool**, cutting the tokens spent on file discovery tool calls. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "headroom", Title: "headroom",
			Category: "skill", Rank: 14,
			EffectiveMultiplier: 1.16,
			Formula:             "1/(1−0.27×0.50)≈1.16 — tool-output/log $-slice × net compression",
			Rationale:           "Reversibly compresses tool outputs/logs (~27% input slice) ~50% → ~16%.",
			TokenMultiplier:     1.1, CostMultiplier: 0.95, Confidence: "low",
			Blurb:         "Summarizes tool calls, logs, and output to reclaim context.",
			Description:   "No-brainer skill that trims routine token overhead.",
			Placeholder:   "**Summarizes tool calls, logs, and command output** so the raw firehose does not fill the context window. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "codebase-memory-mcp", Title: "codebase-memory-mcp",
			Category: "skill", Rank: 15,
			EffectiveMultiplier: 1.10,
			Formula:             "1/(1−0.12×0.70)≈1.10 — structural-nav $-slice × reduction (shaded from the 10× paper for schema overhead/rework)",
			Rationale:           "Caches codebase structure so agents skip re-reading (~12% slice) → ~10%.",
			TokenMultiplier:     1.2, CostMultiplier: 0.9, Confidence: "low",
			Blurb:         "MCP server that caches codebase memory to avoid re-reading files.",
			Description:   "MCP server that caches codebase memory to avoid re-reading files into context.",
			Placeholder:   "An **MCP server** that caches codebase memory so agents avoid re-reading the same files into context turn after turn. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "deepwiki-rs", Title: "deepwiki-rs",
			Category: "skill", Rank: 16,
			EffectiveMultiplier: 1.04,
			Formula:             "1/(1−0.08×0.50)≈1.04 — architecture-discovery $-slice × reduction",
			Rationale:           "Precomputed architecture docs cut exploratory greps on the ~8% orientation slice → ~4%.",
			TokenMultiplier:     1.15, CostMultiplier: 0.92, Confidence: "low",
			Blurb:         "Generates compact repo wikis so agents read summaries, not whole trees.",
			Description:   "Generates compact repo wikis so agents read summaries instead of whole trees.",
			Placeholder:   "Generates **compact repo wikis** so agents read a concise summary instead of walking the whole source tree. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "agent-reach", Title: "Agent-Reach",
			Category: "super-tool", Rank: 20,
			EffectiveMultiplier: 1.03,
			Formula:             "1/(1−0.15×0.15)≈1.03 — web read/search $-slice × modest reduction incl. avoided failed round-trips",
			Rationale:           "Mostly a capability; small token effect from cleaner reads + fewer failed round-trips → ~3%.",
			TokenMultiplier:     1.3, CostMultiplier: 0.85, Confidence: "low",
			Blurb:         "Seamless high-quality online search for agents; fewer round-trips.",
			Description:   "Super tool: broadens what a single agent turn can accomplish, reducing round-trips.",
			Placeholder:   "A super tool that lets agents do **seamless, high-quality online search**, broadening what a single agent turn accomplishes and reducing round-trips. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "no-mistakes-pipeline", Title: "no-mistakes pipeline (generic quality-gate)",
			Category: "super-tool", Rank: 21,
			EffectiveMultiplier: 1.02,
			Formula:             "1/((1−0.24×0.35)+0.06)≈1.02 — rework $-slice × reduction minus gate overhead",
			Rationale:           "Cuts rework tokens but the quality gate adds overhead → net ~2%.",
			TokenMultiplier:     1.2, CostMultiplier: 0.85, Confidence: "low",
			Blurb:         "Quality-gate that improves code shipment and cuts rework tokens.",
			Description:   "No canonical product — modeled as a generic quality-gate pipeline that cuts rework tokens. Flagged low-confidence.",
			Placeholder:   "Improves code shipment by gating on quality, cutting the **rework tokens** spent re-fixing mistakes. There is no single canonical product, so this is modeled as a **generic quality-gate pipeline** and flagged low-confidence.",
			ActionOptions: commonActions(),
		},
		{
			ID: "babysitter", Title: "Babysitter (PR-Babysitter)",
			Category: "super-tool", Rank: 22,
			EffectiveMultiplier: 1.08,
			Formula:             "1/(1−0.12+0.05)≈1.08 — early-caught drift/rework $-slice minus monitor overhead",
			Rationale:           "Catches drift early to prevent rework, minus per-turn monitor overhead → ~8%.",
			TokenMultiplier:     1.2, CostMultiplier: 0.85, Confidence: "low",
			Blurb:         "Turn-by-turn quality monitor that supervises long agent runs.",
			Description:   "Super tool that supervises long agent runs. Name collision (a5c-ai vs PR-Babysitter) — pinned to PR-Babysitter.",
			Placeholder:   "A **turn-by-turn quality monitor** that supervises long agent runs and catches drift early. Name collision (a5c-ai vs PR-Babysitter) — **pinned to PR-Babysitter**. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		// ---------------------------------------------------------------------
		// Extended catalog entries (extended vision) — carried as DATA so the menu
		// and score engine pick them up with no logic change (VAL-MENU-001 /
		// VAL-MENU-REG-001). Detection is not wired for these behavioral entries,
		// so they render "not present" rather than a false green.
		// ---------------------------------------------------------------------
		{
			ID: "model-auto-select", Title: "Model auto-select (per-task optimal model)",
			Category: "extended", Rank: 30,
			EffectiveMultiplier: 2.0,
			Formula:             "PROPOSED (low-confidence) — right-size model per task: route simple work off Opus (5/25) to Sonnet (3/15)/Haiku (1/5); ~×2 blended, pending calibration",
			Rationale:           "Running every task on the priciest model wastes money; auto-selecting the cheapest adequate model ~halves blended cost.",
			TokenMultiplier:     1.25, CostMultiplier: 0.8, Confidence: "low",
			Blurb:         "Subagents / teams / ultracode pick the optimal model per task importance & budget.",
			Description:   "Subagents, agent teams, and ultracode choose the most optimal model given task importance, simplicity, and budget.",
			Placeholder:   "Have subagents, agent teams, and ultracode **automatically choose the optimal model** for each task given its importance, simplicity, and (later) budget — instead of running everything on the most expensive model. Multiplier is a low-confidence estimate (to be expanded on later).",
			ActionOptions: commonActions(),
		},
		{
			ID: "claude-codex-deferral", Title: "Claude→Codex deferral (efficient workers)",
			Category: "extended", Rank: 31,
			EffectiveMultiplier: 3.36,
			Formula:             "PROPOSED — same economics as Codex utilization (×3.36), applied to deferring Claude subagent work to Codex",
			Rationale:           "Deferring Claude subagent work to Codex = same ~3.36× economics as Codex utilization.",
			TokenMultiplier:     1.3, CostMultiplier: 0.5, Confidence: "low",
			Blurb:         "Defer Claude subagents to Codex as cheaper, more token-efficient workers.",
			Description:   "Defer Claude subagents to Codex as efficient workers (more token-efficient and cheaper for the same quality).",
			Placeholder:   "**Defer Claude subagents to Codex** as efficient workers: Codex is more token-efficient and cheaper for the same level of quality, so routine sub-work is cheaper without changing your main driver.\n\n**Caveat:** the cheaper / more-efficient framing is a **low-confidence, caveated estimate** (see also Codex utilization).",
			ActionOptions: commonActions(),
		},
	}
}

// CatalogPath returns the editable override path for the recommendation
// catalog: $XDG_CONFIG_HOME/tokenomics/catalog.json, defaulting to
// ~/.config/tokenomics/catalog.json. The file need not exist; LoadCatalog
// falls back to the embedded default set when it is absent. This is the
// user-editable source a user adds recommendations (with multipliers) to
// (VAL-MENU-REG-001), and it lives under the tool's own config dir — never a
// harness directory (AGENTS.md hard rule #1).
func CatalogPath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "tokenomics", "catalog.json")
}

// DefaultCatalog returns a registry pre-populated with the embedded default
// recommendation catalog (biggest-savings-first ordering preserved by Rank).
func DefaultCatalog() *registry.CatalogRegistry {
	r := registry.NewCatalogRegistry()
	for _, rec := range defaultRecommendations() {
		if err := r.Register(rec); err != nil {
			panic(err) // duplicate ID in the embedded default set is a build error
		}
	}
	return r
}

// LoadCatalog returns the recommendation catalog seeded with the embedded
// defaults and then merged with the user-editable source at path (a JSON array
// of Recommendation objects). A user entry with a new ID is ADDED; one whose ID
// matches a default OVERRIDES that default's fields/multipliers. Adding a
// recommendation is therefore a pure data edit that appears in the menu and is
// consumed by the score engine with no logic change (VAL-MENU-REG-001).
//
// An absent file is not an error — the embedded defaults are returned. A present
// but malformed file returns the defaults plus a wrapped error so callers can
// degrade gracefully rather than lose the whole catalog.
func LoadCatalog(path string) (*registry.CatalogRegistry, error) {
	r := DefaultCatalog()
	if path == "" {
		return r, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return r, nil
		}
		return r, fmt.Errorf("providers: read catalog %s: %w", path, err)
	}
	var userRecs []registry.Recommendation
	if err := json.Unmarshal(data, &userRecs); err != nil {
		return r, fmt.Errorf("providers: parse catalog %s: %w", path, err)
	}
	for _, rec := range userRecs {
		if err := r.Upsert(rec); err != nil {
			return r, fmt.Errorf("providers: catalog entry %q: %w", rec.ID, err)
		}
	}
	return r, nil
}
