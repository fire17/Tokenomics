package providers

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"

	"tokenomics/internal/core/msg"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/safeio"
	"tokenomics/internal/core/usercatalog"
)

// init wires the seeded/shipped-ID guard into the authored-recs store so
// usercatalog.Add refuses IDs that would shadow a shipped recommendation, and
// the SAME guard into the messaging suggestion ingest (msg.ReservedRecID,
// VAL-SUGGEST-003) so an ingested kind:suggestion can't shadow one either. It
// is dependency inversion (usercatalog and msg stay free of any import of
// these defaults), so there is no import cycle.
func init() {
	reserved := func(id string) bool {
		_, ok := DefaultCatalog().Get(id)
		return ok
	}
	usercatalog.Reserved = reserved
	msg.ReservedRecID = reserved
}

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
// multiplier-rationale.md). model-auto-select (×1.3) and claude-codex-deferral
// (×1.3) are the two extended routing levers: recalibrated from their old ×2.0 /
// ×3.36 PROPOSED placeholders to slice-diluted whole-session values (docs/
// extended-rec-calibration.md), still low-confidence pending per-user calibration,
// and flagged IncompatibleWith (Overlap) against codex-utilization / model-auto-
// select so the engine counts only the strongest routing lever instead of
// double/triple-counting the one underlying "route work to cheaper compute" lever.
func defaultRecommendations() []registry.Recommendation {
	return []registry.Recommendation{
		// -------------------------------------------------------------------
		// PINNED SPOTLIGHT (mock / placeholder) — 0SHOT-DISTILATION.
		// Now at the BOTTOM of the Methods section: Rank 4 sorts it AFTER
		// auto-compaction (Rank 3) and before the no-brainer skills (Rank 8+), so it
		// renders last among the methods. Every value here — multiplier, formula,
		// confidence — is a MOCK placeholder; the user supplies the real details
		// later. Detection is intentionally NOT wired (no method rule / signature
		// for this ID), so it renders "not present" (○) rather than a false green.
		// The modest ×2.0 keeps it below the real inactive levers so it never
		// hijacks the derived NEXT-BEST-ACTION.
		// -------------------------------------------------------------------
		{
			ID: "0shot-distilation", Title: "Bestow - Auto-0Shot-Distilation",
			Category: "method", Rank: 4,
			EffectiveMultiplier: 2.0,
			Formula:             "mock — placeholder; real derivation TBD (0-shot distillation of Early HF Waves OPT + other patterns from creations)",
			Rationale:           "(mock — details TBD) Placeholder for a zero-shot distillation lever that distills Early HF Waves OPT and other patterns from creations — nexus, AutoCompact, tracks, doctrine, cship, identify — into a single recommendation. The multiplier, confidence, and detection here are all mock values pending the user's real details.",
			TokenMultiplier:     1.5, CostMultiplier: 0.9, Confidence: "low",
			Scope:         "Saves across all sessions (distills patterns · mock)",
			Blurb:         "(mock — details TBD) 0-shot distillation of Early HF Waves OPT + other patterns from creations (nexus, AutoCompact, tracks, doctrine) — mock placeholder, at the bottom of Methods.",
			Description:   "(mock — details TBD) Placeholder for a zero-shot distillation lever, at the bottom of the Methods section. Distills Early HF Waves OPT and other patterns from creations — nexus, AutoCompact, tracks, doctrine, cship, identify — into one recommendation. Multipliers and detection are mock; the user supplies the real details later.",
			Placeholder:   "**(mock — placeholder, now at the bottom of the Methods section — details TBD.)**\n\n**Bestow - Auto-0Shot-Distilation** distills **Early HF Waves OPT** and other patterns from creations into a single zero-shot tokenomics lever. The distillation patterns it draws on are real entries from the creations registry: **nexus**, **AutoCompact**, **tracks**, **doctrine**, **cship**, and **identify**.\n\nEverything here — the multiplier, formula, confidence, detection, and action wiring — is a **mock value**; the user will supply the real details later. Detection is intentionally not wired, so this entry renders **not present** rather than a false green.",
			ActionOptions: commonActions(),
		},
		{
			ID: "plan-arbitrage", Title: "Plan arbitrage (subsidized Max plan)",
			Category: "method", Rank: 1,
			EffectiveMultiplier: 40,
			Formula:             "≈ Max-plan API list-price value ÷ prorated subscription, computed live from real usage; ×40 is the Max-$200 upper-bound anchor (~40× / $8000 API value)",
			Rationale:           "Heavy non-sensitive work on a heavily-subsidized Max plan yields far more list-price value than the flat subscription. The mechanism is straight arbitrage: run heavy, non-sensitive workloads under a heavily-subsidized Max ($200) plan whose API list-price value can far exceed the flat monthly fee. It pays off most for genuinely heavy users and needs a multi-account router so work spreads across accounts and no single one is throttled. The ×40 figure is the Max-$200 upper-bound anchor (~40× / ~$8000 of API list value); it is computed LIVE from your real usage (actual tokens × API list ÷ prorated plan cost) and is defensible only as an upper bound — never a hardcoded 40× / $8000 claim. Caveat: personal accounts may be trained on, so gate this to non-sensitive work and keep sensitive/enterprise work on API or an enterprise plan (confidence: high).",
			TokenMultiplier:     1.0, CostMultiplier: 0.1, Confidence: "high",
			Scope:         "Saves on model spend (subsidized Max plan)",
			Blurb:         "Run heavy non-sensitive work under a subsidized Max plan; live list-price value ≫ the flat subscription.",
			Description:   "Run heavy, non-sensitive usage under a heavily-subsidized Max plan so live list-price value far exceeds the flat subscription. The multiplier is computed live (actual tokens × API list ÷ prorated plan cost) and treated as an upper bound, never a hardcoded 40× / $8000 claim. Needs a multi-account router to avoid throttling, and is gated to non-sensitive work because personal accounts may be trained on.",
			Placeholder:   "Run heavy, **non-sensitive** workloads under a heavily-subsidized Max ($200) plan whose API list-price value can far exceed the flat subscription. The exact multiplier is **computed live** from your real usage (actual tokens × API list ÷ prorated plan cost) — it is defensible only as an upper bound and is **never a hardcoded 40× / $8000** claim.\n\n**Needs a multi-account router** to spread work across accounts so no single account is throttled.\n\n**Caveat:** personal accounts may be **trained on**, so gate this to **non-sensitive work**, monitor account usage, and keep sensitive/enterprise work on API or an enterprise plan.",
			ActionOptions: commonActions(),
		},
		{
			ID: "codex-utilization", Title: "Codex utilization for cheaper/efficient work",
			Category: "method", Rank: 2,
			EffectiveMultiplier: 3.36,
			Formula:             "1 / (BasePriceRatio 0.87 × TokenizerCompression 0.77 × AgenticEfficiency 0.44) = 3.36 — Claude Opus 4.8 ≈ 3.36× the cost of GPT-5.5 for equivalent agentic work",
			Rationale:           "Deferring suitable work to Codex (GPT-5.5) is ~3.36× cheaper for comparable quality (base price × tokenizer compression × agentic efficiency). Codex acts as an efficient workhorse for token-heavy work, and because Claude can spawn a Codex subagent, even a Claude-first stack can push suitable work onto it. It helps most on large, routine, or token-heavy sub-tasks where the extra quality of the priciest model is not needed. The ×3.36 combines three factors — base price ratio, GPT tokenizer compression, and agentic efficiency — so Claude Opus 4.8 costs roughly 3.36× a GPT-5.5 run of equivalent agentic work. Caveat: the cheaper / more-token-efficient / similar-performance framing is a low-confidence, caveated estimate (clearly cheaper vs Sonnet, less so vs Opus), shown as a configurable estimate rather than asserted as fact (confidence: medium).",
			TokenMultiplier:     1.3, CostMultiplier: 0.5, Confidence: "medium",
			Scope:         "Saves on token-heavy work (defers to Codex)",
			Blurb:         "Defer suitable work to Codex — Claude can spawn a Codex subagent as an efficient workhorse.",
			Description:   "Defer suitable, token-heavy work to Codex (GPT-5.5), which is more token-efficient and cheaper than Opus for comparable quality; Claude can spawn a Codex subagent so a Claude-first stack still benefits. Clearly cheaper vs Sonnet, less so vs Opus, so the efficiency claim is a configurable, caveated estimate rather than an asserted saving.",
			Placeholder:   "Defer suitable work to Codex as an efficient workhorse. **Claude can spawn a Codex subagent**, so even a Claude-first stack can push token-heavy work onto Codex.\n\nCodex is roughly **2× cheaper** and, as a **configurable estimate**, about **2× more token-efficient** for comparable quality — it can reach similar results for fewer tokens, or double the task horizon at the same token count.\n\n**Caveat:** the \"cheaper / more token-efficient / similar performance\" framing is a **low-confidence, caveated estimate** (clearly cheaper vs Sonnet, less so vs Opus). It is configurable and shown with a caveat, not asserted as fact.",
			ActionOptions: commonActions(),
		},
		{
			ID: "auto-compaction", Title: "Auto-compaction / context hygiene",
			Category: "method", Rank: 3,
			EffectiveMultiplier: 3.67,
			Formula:             "1 / (sum(1..5)/sum(1..10)) = 55/15 = 3.67 — context cost stacks each turn; compacting at ~50% removes most of the accumulated per-turn cost on long tasks",
			Rationale:           "Because context re-processing cost accumulates every turn, compacting earlier removes far more than half the total tokens on long-horizon tasks. Enabling auto-compaction at ~50% context keeps long-running work lean so each turn re-sends far fewer tokens. It matters most on long, multi-turn tasks where a growing transcript is re-read (and re-billed) every single turn; on short tasks the effect is negligible. The ×3.67 reflects that per-turn context cost stacks like sum(1..5)/sum(1..10) = 15/55, so compacting at the halfway point removes the bulk of the accumulated re-processing cost — a large saving computed from real usage, not asserted as a fixed >70% claim. It is scored green only when the compaction setting is detectably enabled, otherwise NA — never falsely green (confidence: medium).",
			TokenMultiplier:     1.7, CostMultiplier: 0.6, Confidence: "medium",
			Scope:         "Saves on long sessions (compacts context)",
			Blurb:         "Auto-compaction at ~50% context keeps long tasks lean; large savings on long-running work.",
			Description:   "Keep context lean with auto-compaction at ~50% so fewer tokens are re-sent each turn on long-running tasks, where per-turn re-processing cost compounds. The saving is computed from real usage, not asserted as a fixed >70% claim. Scored green only when the setting is detectably enabled, else NA — never falsely green.",
			Placeholder:   "Enable **auto-compaction at ~50% context** so long-running tasks re-send far fewer tokens each turn. For long tasks this plausibly saves a large share of cost (computed from real usage, **not asserted** as a fixed \">70%\" claim).\n\nGreen only when the compaction setting is **detectably enabled**; otherwise it shows **NA** (never falsely green).",
			ActionOptions: commonActions(),
		},
		{
			ID: "nexus", Title: "Nexus (async session control plane)",
			Category: "skill", Rank: 8,
			EffectiveMultiplier: 1.10,
			Formula:             "qualitative — reliably delivers context hygiene (auto-compaction) + async recipe delivery; the compaction token win flows through the auto-compaction lever, so this is scored as a modest ~10% standalone enabler to avoid double-counting that mechanism",
			Rationale:           "Nexus is an async, recipe-based control plane for AI-coding sessions: it queues a recipe (compact, prompt, skill, or custom command) for a session and delivers it into the live composer the moment the session is ready (input clear of user text + idle), via a single non-blocking, detached, singleton background worker. Its token leverage is mostly as an ENABLER — it makes context hygiene (auto-compaction) reliable and hands-free and keeps sessions unblocked so work does not stall — rather than a direct token reducer. Because its headline saving (compacting long sessions) is already captured by the auto-compaction lever, it is scored as a modest ~10% standalone effect to avoid double-counting that same mechanism; its independent value is the async delivery, singleton no-duplication, and instant-on-ready dispatch. It helps most on long, multi-session workflows and is near-inert on short one-shot tasks (confidence: low).",
			TokenMultiplier:     1.05, CostMultiplier: 0.95, Confidence: "low",
			Scope:         "Saves on long sessions (reliable auto-compaction)",
			Blurb:         "Async recipe control plane — delivers compact/prompt/skill/command into a session the moment it's idle.",
			Description:   "Async, recipe-based control plane for AI-coding sessions: queue a recipe (compact, prompt, skill, custom command) and Nexus delivers it into the live composer the moment the session is idle + input-clear, via a singleton non-blocking background worker. Mostly a context-hygiene ENABLER (it makes auto-compaction reliable) plus async delivery; scored ~×1.10 standalone to avoid double-counting the compaction lever. Low-confidence.",
			Placeholder:   "**Nexus** is an async, recipe-based **control plane** for AI-coding sessions. Queue a recipe — `compact`, a prompt, a skill, or a custom command — for a session and Nexus delivers it into the **live composer the moment the session is ready** (input clear of your text + idle), via a single **non-blocking, detached, singleton** background worker.\n\nIts token leverage is mostly as an **enabler**: it makes context hygiene (**auto-compaction**) reliable and hands-free and keeps sessions unblocked so work never stalls. Because the compaction saving is already counted under the auto-compaction lever, Nexus is scored as a **modest ~10% standalone** effect (to avoid double-counting); its independent value is async delivery, no-duplication, and instant-on-ready dispatch. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "choreo", Title: "Choreo (live swarm-viewer for agent teams)",
			Category: "skill", Rank: 9,
			EffectiveMultiplier: 1.02,
			Formula:             "qualitative — observability/DX tool; negligible direct token effect, small indirect via catching a runaway subagent early",
			Rationale:           "Choreo is a background service that makes spawned tmux subagents appear beside their parent automatically: when a lead spawns teammates (a claude-swarm-<pid> tmux server), it splits the lead's pane and attaches a live viewer, then reaps it when the swarm drains. It is primarily an OBSERVABILITY / developer-experience tool for parallel agent-team and subagent work — it changes no tokens directly. Its only token effect is indirect and small: seeing a subagent go off-track early lets you stop wasted work before it snowballs (similar in spirit to a turn-by-turn monitor, but purely visual). It helps most when running many parallel subagents you want to watch live, and is inert for single-session work (confidence: low).",
			TokenMultiplier:     1.02, CostMultiplier: 0.99, Confidence: "low",
			Scope:         "Saves on agent fleets (catches drift early)",
			Blurb:         "Auto-attaches a live viewer pane beside a lead when it spawns tmux subagents; reaps on drain.",
			Description:   "DX/observability service: auto-attaches a live swarm-viewer tmux pane beside the parent whenever a Claude Code lead spawns subagents (claude-swarm-<pid> server), reaping it when the swarm drains. Makes parallel agent-team work watchable live. Negligible direct token effect (~×1.02, low-confidence); small indirect value from catching a runaway subagent early.",
			Placeholder:   "**Choreo** makes spawned tmux subagents **appear beside their parent automatically**. When a lead spawns teammates (a `claude-swarm-<pid>` tmux server), Choreo splits the lead's pane, attaches a **live viewer**, and reaps it when the swarm drains — controlled by `/choreo` (on/off/bare-toggle), globally persisted, flock-guarded single worker.\n\nIt is primarily an **observability / DX** tool for parallel agent-team and subagent work: it changes **no tokens directly**. Its only token effect is indirect and small — seeing a subagent drift early lets you stop wasted work before it snowballs. It helps most when you run many parallel subagents you want to watch live. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "cship", Title: "cship statusline",
			Category: "skill", Rank: 10,
			EffectiveMultiplier: 1.10,
			Formula:             "qualitative — live cost/context awareness nudges behavior ~10%",
			Rationale:           "Surfacing live cost/usage/context in the statusline makes waste visible, modestly improving behavior. cship is a Rust Claude Code statusline that computes the active model, usage-limits, running cost, and a context-fill bar directly in your prompt, so you notice token waste as it happens rather than after the bill. It helps continuously and passively across every session: it changes no tokens directly, it just nudges you toward leaner habits. The ×1.10 is a qualitative estimate — live cost/context awareness plausibly trims wasteful behavior by roughly 10%. It is already detected present on this machine (confidence: high).",
			TokenMultiplier:     1.05, CostMultiplier: 0.97, Confidence: "high",
			Scope:         "Saves on all sessions (live cost visibility)",
			Blurb:         "Rust Claude Code statusline: live model / usage-limits / cost / context bar.",
			Description:   "Rust Claude Code statusline computing model, usage-limits, cost, and a context-fill bar — surfacing token economics live in the prompt so waste is visible as it happens. A passive nudge (~10%, qualitative) toward leaner habits. Detected present on this machine.",
			Placeholder:   "A Rust Claude Code **statusline** that computes the active model, usage-limits, running cost, and a context-fill bar — surfacing token economics live in your prompt so you notice waste as it happens instead of after the bill. It changes no tokens directly; it is a passive, always-on nudge toward leaner habits, and the ~10% figure is a qualitative estimate. Detected present on this machine.",
			ActionOptions: commonActions(),
		},
		{
			ID: "ponytail", Title: "ponytail",
			Category: "skill", Rank: 11,
			EffectiveMultiplier: 1.12,
			Formula:             "1/(1−0.20×0.55)≈1.12 — marketing 47–77% cost-cut is a single-shot artifact; real agentic ≈11% on a cache-read-dominated mix",
			Rationale:           "A no-brainer coding skill (not for testing) that trims routine code-output tokens by steering the model to write leaner code. It touches only the code fraction of output tokens — it does not shrink cache-reads, file-reads, searches, or logs, and it slightly adds a per-turn ruleset overhead — so it helps most during build-heavy coding and is near-inert during read/debug/refactor phases. The headline 47–77% cost-cut is a single-shot artifact (the author himself retracted it); the defensible end-to-end agentic figure is roughly −20% cost, and because total spend is dominated by cheap cache-reads the whole-session effect lands at ~11%, i.e. ×1.12. A real but modest win, not a headline multiplier (confidence: low).",
			TokenMultiplier:     1.1, CostMultiplier: 0.95, Confidence: "low",
			Scope:         "Saves on building (writes leaner code)",
			Blurb:         "No-brainer coding skill (not for testing) that trims routine token overhead.",
			Description:   "No-brainer coding skill (not for testing) that steers the model to write leaner code, trimming the code fraction of output tokens. Helps most in build-heavy coding, near-inert on read/debug. The marketing 47–77% cut was retracted; on a cache-read-dominated mix the real effect is ~11% (low-confidence).",
			Placeholder:   "A no-brainer skill for **coding** (but not for testing) that steers the model to write leaner code, trimming the code fraction of output tokens. It does not shrink cache-reads, file-reads, searches, or logs and slightly adds a per-turn ruleset overhead, so it helps most in build-heavy work and is near-inert during read/debug/refactor. The headline 47–77% cost-cut was retracted by the author as a single-shot artifact; the defensible whole-session effect is ~11% because cheap cache-reads dominate total spend. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "caveman", Title: "caveman",
			Category: "skill", Rank: 12,
			EffectiveMultiplier: 1.04,
			Formula:             "1/(1−0.28×0.30×0.45)≈1.04 — output$-share × compressible-prose-share × honest per-prose reduction",
			Rationale:           "Cuts verbal context — inter-step narration, plan/explanation prose, and wrap-up summaries — without touching the code itself. It preserves code, diffs, tool-call args, error strings and URLs verbatim and leaves thinking/reasoning tokens untouched, so it only ever compresses the compressible-prose sliver of visible output. That makes it most useful in chatty, explanation- or review-heavy sessions and least useful in dense coding, where output is mostly code and reasoning it cannot compress (independent benchmarks measured only ~13–21% blended output reduction on real coding tasks). The marketing ~75% output cut applies only to that narrow prose slice, so on a coding-heavy dollar mix the net effect is ~4%, i.e. ×1.04 — the lowest-leverage of the output-focused tools (confidence: low).",
			TokenMultiplier:     1.1, CostMultiplier: 0.95, Confidence: "low",
			Scope:         "Saves on chatty sessions (compresses prose)",
			Blurb:         "Cuts verbal context without affecting code.",
			Description:   "No-brainer skill that compresses natural-language prose (narration, explanations, summaries) in visible output while preserving code, diffs, tool args, and thinking tokens verbatim. Helps chatty/review-heavy sessions, least on dense coding. Net whole-session effect ~4% (low-confidence).",
			Placeholder:   "A no-brainer skill that **cuts verbal context** (narration, plan/explanation prose, summaries) without affecting the code itself — it preserves code, diffs, tool-call args, error strings, URLs, and thinking/reasoning tokens verbatim. It only compresses the compressible-prose sliver of visible output, so it helps most in chatty, explanation- or review-heavy sessions and least in dense coding (independent benchmarks saw only ~13–21% blended reduction there). The ~75% marketing cut applies only to that narrow slice, so the whole-session effect is ~4%. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "semble", Title: "Semble",
			Category: "skill", Rank: 13,
			EffectiveMultiplier: 1.37,
			Formula:             "1/(1 − share×reduction) = 1/(1 − 0.30×0.90) ≈ 1.37 — an indexed semantic-search query collapses the ~30% lookup slice (locate symbols/callers/defs + the orient-reads it triggers) ~10× (one query+result vs a multi-round grep/find/read sweep); range ×1.29–×1.46 as lookups span 25–35% of session tokens",
			Rationale:           "Replaces multi-round grep/find/read sweeps with one indexed semantic-search query, cutting the tokens spent locating symbols, callers, and definitions. Model: a single lookup — the locate plus the orientation reads it triggers — is ~10× cheaper on semble (one query + a compact ranked result vs several tool rounds that dump match lists and whole file bodies into context), a conservative floor below semble's own ~98%-fewer-tokens benchmark (a high-recall strawman ceiling). Weighting that ~10× (≈90%) per-lookup drop by the lookup slice of a coding session — the locate/orient loop is ~30% of session tokens (range 25–35%, larger than isolated-grep-alone because semble also absorbs the follow-up reads done purely to orient) — yields a whole-session effect of 1/(1−0.30×0.90) ≈ ×1.37, a ~27% cut. It touches ONLY the exploratory locate/navigate loop — not model output/edits, full reads of files you are about to edit, tool/build logs, or the system prompt — so it helps most on heavy monorepo exploration and least when editing already-known files. Confidence is medium: the number is DERIVED from a defensible session-token breakdown and a 10×-per-lookup anchor, not per-user measured, and field reports are mixed (one test even showed grep winning end-to-end), so it is not high (confidence: medium).",
			TokenMultiplier:     1.37, CostMultiplier: 0.73, Confidence: "medium",
			Scope:         "Saves on all code lookups (replaces grep/find)",
			Blurb:         "Replaces find/grep with far more token-efficient search tool calls.",
			Description:   "No-brainer skill that replaces multi-round grep/find/read sweeps with one indexed semantic-search query for locating symbols, callers, and definitions. Model: ~10× fewer tokens per lookup (a conservative floor below semble's ~98% strawman) across the ~30% of session tokens spent locating + orienting, netting a whole-session ×1.37 (~27% cut) via 1/(1−0.30×0.90). Touches only the explore/navigate loop, not code-gen or read-to-edit source. Medium-confidence (modeled, not per-user measured; field reports mixed).",
			Placeholder:   "Replaces multi-round **grep/find/read sweeps** with a single **indexed semantic-search query**, cutting the tokens spent locating symbols, callers, and definitions. Each lookup — the locate plus the orientation reads it triggers — is roughly **10× cheaper** (one query + a compact ranked result vs several tool rounds that dump match lists and whole file bodies), a conservative floor below semble's own ~98%-fewer-tokens benchmark (a high-recall strawman). The locate/orient loop is about **30% of a coding session's tokens** (range 25–35%), so the ~10× per-lookup drop nets a whole-session **×1.37 (~27%)**: 1/(1−0.30×0.90). It touches only the exploratory locate/navigate loop — not model output/edits, full reads of files you are about to edit, tool/build logs, or the system prompt — so it helps most on heavy monorepo exploration and least when editing already-known files. **Confidence: medium** — derived from a session-token breakdown and a 10×-per-lookup anchor, not per-user measured, and field reports are mixed (one test even showed grep winning end-to-end).",
			ActionOptions: commonActions(),
		},
		{
			ID: "headroom", Title: "headroom",
			Category: "skill", Rank: 14,
			EffectiveMultiplier: 1.16,
			Formula:             "1/(1−0.27×0.50)≈1.16 — tool-output/log $-slice × net compression",
			Rationale:           "Reversibly compresses the injected-context firehose — file-reads, code-search dumps, and tool/test/build/MCP logs — so the raw output does not fill the context window. Because each injected chunk is cache-written once and then re-read every later turn, shrinking it cuts both the write and every recurring read, which compounds over long sessions; it helps most on long, tool- and log-heavy runs and least on short, pure-code sessions. Accuracy-preserving compression on structured/tool content is only ~19–32% (the 90%+ peaks are noisy log dumps, not a blended coding day), so on the ~27% tool-output/log dollar slice at ~50% realized reduction the whole-session effect is ~16%, i.e. ×1.16 (confidence: low).",
			TokenMultiplier:     1.1, CostMultiplier: 0.95, Confidence: "low",
			Scope:         "Saves on tool/log output (compresses context)",
			Blurb:         "Summarizes tool calls, logs, and output to reclaim context.",
			Description:   "No-brainer skill that reversibly compresses injected context — file-reads, search dumps, and tool/test/build logs — that would otherwise be cache-read every turn. Compounds on long, tool/log-heavy runs. On the ~27% log/tool slice at ~50% reduction the whole-session effect is ~16% (low-confidence).",
			Placeholder:   "**Summarizes tool calls, logs, and command output** so the raw firehose does not fill the context window. Each injected chunk is cache-written once then re-read every later turn, so compressing it cuts both the write and every recurring read — a saving that compounds on long, tool- and log-heavy sessions and is small on short, pure-code work. Accuracy-preserving compression on structured/tool content is only ~19–32% (the 90%+ peaks are noisy log dumps), so on the ~27% log/tool slice at ~50% reduction the whole-session effect is ~16%. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "codebase-memory-mcp", Title: "codebase-memory-mcp",
			Category: "skill", Rank: 15,
			EffectiveMultiplier: 1.10,
			Formula:             "1/(1−0.12×0.70)≈1.10 — structural-nav $-slice × reduction (shaded from the 10× paper for schema overhead/rework)",
			Rationale:           "An MCP server that caches a structural map of the codebase so agents skip re-grepping and re-reading the same files to orient turn after turn. It substitutes only for structural navigation — it does not touch expensive output/code-gen, the real source an edit must read, or test/build logs — so it helps most on large or unfamiliar monorepos and cross-session re-orientation. The marketing 99% / 120× figure is a hand-picked structural-query demo; the reproducible number is ~10× fewer tokens per structural query at ~90% answer-quality parity. Applied to the ~12% of spend that is structural navigation, that nets a whole-session effect of ~10%, i.e. ×1.10 (confidence: low).",
			TokenMultiplier:     1.2, CostMultiplier: 0.9, Confidence: "low",
			Scope:         "Saves on repo navigation (caches code map)",
			Blurb:         "MCP server that caches codebase memory to avoid re-reading files.",
			Description:   "MCP server that caches a structural map of the codebase so agents skip re-grepping/re-reading files to orient. Substitutes only for structural navigation, not code-gen or read-to-edit source. The 99%/120× headline is a demo; reproducible is ~10× per structural query, netting ~10% on the ~12% navigation slice (low-confidence).",
			Placeholder:   "An **MCP server** that caches a structural map of the codebase so agents avoid re-grepping and re-reading the same files to orient turn after turn. It substitutes only for structural navigation — not expensive output/code-gen, the source an edit must actually read, or test/build logs — so it helps most on large or unfamiliar monorepos and cross-session re-orientation. The 99% / 120× headline is a hand-picked structural-query demo; the reproducible figure is ~10× fewer tokens per structural query, which on the ~12% navigation slice nets a ~10% whole-session effect. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "deepwiki-rs", Title: "deepwiki-rs",
			Category: "skill", Rank: 16,
			EffectiveMultiplier: 1.04,
			Formula:             "1/(1−0.08×0.50)≈1.04 — architecture-discovery $-slice × reduction",
			Rationale:           "Generates a compact, precomputed repo wiki (a C4-style architecture digest) so agents read a concise summary instead of walking the whole source tree to orient. It substitutes only for the orientation/discovery slice — the grep + tree-walk + read-to-trace-call-paths done before any code is written — so it helps most on cold starts in large or unfamiliar repos and little on warm, already-loaded sessions. The producer's ~90–95% figures are generation-side or single-scenario numbers; discount them for staleness (the snapshot drifts from HEAD, so the agent still greps to verify) and for the fact that a digest answers where/how, not the line-level code an edit still needs. On the ~8% orientation slice this nets ~4%, i.e. ×1.04 (confidence: low).",
			TokenMultiplier:     1.15, CostMultiplier: 0.92, Confidence: "low",
			Scope:         "Saves on repo orientation (precomputed wiki)",
			Blurb:         "Generates compact repo wikis so agents read summaries, not whole trees.",
			Description:   "Generates a compact, precomputed C4-style architecture wiki so agents read a summary instead of walking the whole tree. Substitutes only for the orientation/discovery slice; helps cold starts on large/unfamiliar repos. Discounted for staleness, it nets ~4% on the ~8% orientation slice (low-confidence).",
			Placeholder:   "Generates a **compact, precomputed repo wiki** (a C4-style architecture digest) so agents read a concise summary instead of walking the whole source tree. It substitutes only for orientation/discovery — the grep + tree-walk + read-to-trace-call-paths done before any code is written — so it helps most on cold starts in large or unfamiliar repos and little on warm sessions. The producer's ~90–95% numbers are generation-side or single-scenario; discounted for staleness and for a digest answering where/how (not the line-level code an edit needs), the ~8% orientation slice nets ~4%. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "progress-report", Title: "Progress-report (full session dossier)",
			Category: "skill", Rank: 17,
			EffectiveMultiplier: 1.03,
			Formula:             "qualitative — reporting/observability skill; negligible direct token effect, small indirect from catching drift + cutting re-explanation on long/hand-off sessions",
			Rationale:           "Progress-report is an extended /report skill that renders a full progress dossier — a verdict-up-front table, enforced progress bars with ETAs on every workstream (done, in-flight, and future), and a fixed section battery (what just happened, the overall ledger, what's next, parallelism/tokenomic opportunities, an honest retrospective, risks/notes). It changes no tokens directly; it is a coordination/observability lever. Its small token effect is indirect: a precise status snapshot catches drift early and removes the wasted tokens of re-deriving 'where are we' or re-explaining state across a compaction or an agent hand-off. It helps most on long-horizon, multi-track missions and is near-inert on quick one-shot tasks (confidence: low).",
			TokenMultiplier:     1.02, CostMultiplier: 0.99, Confidence: "low",
			Scope:         "Saves on long missions (cuts re-explaining state)",
			Blurb:         "Full session/mission dossier — progress bars, ETAs, and a fixed section battery so you always know exactly where things stand.",
			Description:   "No-brainer skill: an extended /report that renders a complete progress dossier (verdict table, enforced progress bars + ETAs on every workstream, and a fixed section battery). Pure coordination/observability — negligible direct token effect (~×1.03, low-confidence); small indirect value from catching drift and cutting re-explanation on long or handed-off sessions.",
			Placeholder:   "**Progress-report** renders a full session/mission **dossier**: a verdict-up-front table, **enforced progress bars with ETAs** on every workstream (done, in-flight, and future), and a fixed section battery — what just happened, the overall ledger, what's next, parallelism/tokenomic opportunities, an honest retrospective, and risks/notes.\n\nIt changes **no tokens directly**; it is a **coordination / observability** lever. Its small token effect is indirect — a precise snapshot catches drift early and removes the wasted tokens of re-deriving \"where are we\" or re-explaining state across a compaction or an agent hand-off. It helps most on long, multi-track missions. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "agent-reach", Title: "Agent-Reach",
			Category: "super-tool", Rank: 20,
			EffectiveMultiplier: 1.03,
			Formula:             "1/(1−0.15×0.15)≈1.03 — web read/search $-slice × modest reduction incl. avoided failed round-trips",
			Rationale:           "Gives agents seamless, high-quality online search so a single turn can find and read what it needs instead of failing and retrying. It is mostly a capability upgrade rather than a token optimizer: the token effect comes from cleaner web reads and fewer failed round-trips, and it helps most on research- or docs-heavy tasks that touch the web. Because web read/search is a small slice of a coding-heavy dollar mix and the realized reduction is modest, the whole-session effect is only ~3%, i.e. ×1.03 (confidence: low).",
			TokenMultiplier:     1.3, CostMultiplier: 0.85, Confidence: "low",
			Scope:         "Saves on web research (fewer failed round-trips)",
			Blurb:         "Seamless high-quality online search for agents; fewer round-trips.",
			Description:   "Super tool that gives agents seamless, high-quality online search, broadening what a single turn accomplishes and reducing failed round-trips. Mostly a capability upgrade; on a coding-heavy mix the token effect is ~3% (low-confidence).",
			Placeholder:   "A super tool that lets agents do **seamless, high-quality online search**, so a single turn can find and read what it needs instead of failing and retrying. It is mostly a capability upgrade rather than a token optimizer — the token effect comes from cleaner web reads and fewer failed round-trips — and it helps most on research- or docs-heavy tasks. Because web search is a small slice of a coding-heavy dollar mix, the whole-session effect is only ~3%. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "no-mistakes-pipeline", Title: "no-mistakes pipeline (generic quality-gate)",
			Category: "super-tool", Rank: 21,
			EffectiveMultiplier: 1.02,
			Formula:             "1/((1−0.24×0.35)+0.06)≈1.02 — rework $-slice × reduction minus gate overhead",
			Rationale:           "A generic quality-gate pipeline that gates code on quality checks to cut the rework tokens spent re-fixing mistakes downstream. It helps most on error-prone, multi-step changes where a mistake would otherwise trigger expensive re-work loops, and less on simple, low-risk edits. There is no single canonical product, so this is modeled as a generic quality gate and flagged low-confidence. The gate itself adds per-run overhead that partly offsets the saved rework, so on the ~24% rework slice the net whole-session effect is only ~2%, i.e. ×1.02 (confidence: low).",
			TokenMultiplier:     1.2, CostMultiplier: 0.85, Confidence: "low",
			Scope:         "Saves on risky changes (gates out rework)",
			Blurb:         "Quality-gate that improves code shipment and cuts rework tokens.",
			Description:   "No canonical product — modeled as a generic quality-gate pipeline that gates code on quality to cut rework tokens. Helps error-prone multi-step changes; the gate's own overhead offsets much of the saving, netting ~2% (low-confidence).",
			Placeholder:   "Improves code shipment by gating on quality, cutting the **rework tokens** spent re-fixing mistakes downstream. It helps most on error-prone, multi-step changes where a mistake would otherwise trigger expensive re-work loops, and less on simple edits. There is no single canonical product, so this is modeled as a **generic quality-gate pipeline** and flagged low-confidence; the gate itself adds per-run overhead that offsets much of the saved rework, netting only ~2% on the ~24% rework slice.",
			ActionOptions: commonActions(),
		},
		{
			ID: "babysitter", Title: "Babysitter (PR-Babysitter)",
			Category: "super-tool", Rank: 22,
			EffectiveMultiplier: 1.08,
			Formula:             "1/(1−0.12+0.05)≈1.08 — early-caught drift/rework $-slice minus monitor overhead",
			Rationale:           "A turn-by-turn quality monitor (PR-Babysitter) that supervises long agent runs and catches drift early, before it snowballs into expensive rework. It helps most on long, autonomous runs where an unsupervised agent can wander off-track for many turns; it adds a small per-turn monitoring overhead that offsets some of the saving. There is a name collision (a5c-ai vs PR-Babysitter) — this entry is pinned to PR-Babysitter. Netting the early-caught drift/rework against the monitor overhead gives a whole-session effect of ~8%, i.e. ×1.08 (confidence: low).",
			TokenMultiplier:     1.2, CostMultiplier: 0.85, Confidence: "low",
			Scope:         "Saves on long agent runs (catches drift early)",
			Blurb:         "Turn-by-turn quality monitor that supervises long agent runs.",
			Description:   "Super tool that supervises long agent runs turn-by-turn, catching drift early to prevent rework. Helps long autonomous runs; per-turn monitor overhead offsets some saving, netting ~8%. Name collision (a5c-ai vs PR-Babysitter) — pinned to PR-Babysitter (low-confidence).",
			Placeholder:   "A **turn-by-turn quality monitor** that supervises long agent runs and catches drift early, before it snowballs into expensive rework. It helps most on long, autonomous runs where an unsupervised agent can wander off-track for many turns, and adds a small per-turn monitoring overhead that offsets some of the saving. Name collision (a5c-ai vs PR-Babysitter) — **pinned to PR-Babysitter**; netting drift/rework against overhead gives ~8%. Multiplier is a low-confidence estimate.",
			ActionOptions: commonActions(),
		},
		{
			ID: "zenith", Title: "Zenith harness (long-horizon completion)",
			Category: "super-tool", Rank: 23,
			EffectiveMultiplier: 1.15,
			Formula:             "qualitative — a completeness/quality harness: SPENDS more tokens on orchestration + validation but prevents premature-stop rework; scored ~×1.15 as value-per-dollar (not token reduction). Anchored by the report's result: best mean rank at less than half a comparable long-horizon harness's per-task cost",
			Rationale:           "Zenith is a continuous-improvement harness for long-running coding tasks: one orchestrator session drives worker and validator subagents through repeated gap-finding, revisable planning, independent verification, adaptive orchestration, and a strict stopping discipline — its premise is that long-running agents fail by STOPPING before the task is truly complete. It does NOT reduce tokens; it deliberately spends MORE (orchestration + independent validation + gates) in exchange for far higher completion and correctness, which avoids the costliest waste of all: shipping incomplete or wrong work that must be redone. Framed in tokens-per-dollar-of-VALUE, that quality lift is modeled as a modest ~×1.15 (it earned the best mean rank at less than half a comparable long-horizon harness's per-task cost, and ranked first on the Frontier SWE benchmark). It helps most on long-horizon, multi-file missions that must reach genuine, verified completion, and is overkill for one-shot edits. Confidence is low pending per-user calibration — the value depends on how often it prevents an expensive incomplete-work redo (confidence: low).",
			TokenMultiplier:     1.1, CostMultiplier: 0.95, Confidence: "low",
			Scope:         "Saves on long missions (avoids incomplete-work redo)",
			Blurb:         "Orchestrator harness that drives long-horizon missions to TRUE, verified completion (gap-find → verify → gate).",
			Description:   "Super tool: a continuous-improvement harness where one orchestrator drives worker/validator subagents via repeated gap-finding, revisable planning, independent verification, and stopping discipline — built because long agents fail by stopping too early. Spends MORE tokens for far higher completion/correctness (value-per-dollar, not token reduction); modeled ~×1.15 (best mean rank at <½ a comparable harness's cost, #1 on Frontier SWE). Low-confidence.",
			Placeholder:   "**Zenith** is a continuous-improvement **harness** for long-running coding tasks (Intelligent Internet's *RALPH→Zenith* report). One **orchestrator** session drives **worker** and **validator** subagents through repeated **gap-finding, revisable planning, independent verification, adaptive orchestration, and strict stopping discipline** — its whole premise is that long-running agents fail not for lack of progress but by **stopping before the task is truly complete**.\n\nIt does **not reduce tokens** — it deliberately spends **more** (orchestration + independent validation + gates) in exchange for far higher completion and correctness, avoiding the costliest waste: shipping incomplete/wrong work that must be redone. As value-per-dollar that quality lift is modeled at a modest **~×1.15** (it earned the best mean rank at **less than half** a comparable long-horizon harness's per-task cost, and ranked **first on Frontier SWE**). Best for long-horizon, multi-file missions that must reach verified completion; overkill for one-shot edits. Multiplier is a low-confidence estimate.\n\n(This is the very harness currently building the Tokenomics enterprise phase.)",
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
			EffectiveMultiplier: 1.3,
			Formula:             "1/(1 − share×reduction) = 1/(1 − 0.40×0.45) ≈ 1.22, nudged to ×1.3 for the downstream cache-read trim; range ×1.1–×1.7 — route only the ~40% routable slice off Opus (5/25), mostly to Sonnet (3/15) not Haiku (1/5)",
			Rationale:           "Running every task on the priciest model wastes money; letting subagents, agent teams, and ultracode auto-select the cheapest adequate model per task right-sizes spend to each task's importance, simplicity, and (later) budget. But only the ROUTABLE slice moves off Opus — the fraction of dollars on routine edits, boilerplate, test/doc generation, and simple refactors (~40% central, 0.20–0.65 range) — and for a coding agent the realistic downshift target is Sonnet (0.6× Opus), not Haiku; the expensive Opus core (orchestration, hard reasoning, long-context cache-reads) dominates dollars even when routine sub-tasks dominate by count. So the honest whole-session effect is 1/(1−0.40×0.45) ≈ ×1.22, nudged to ×1.3 (~23% blended cut) for the second-order trim to the downstream cache-read tax when cheaper/terser workers emit less context to re-read. The prior ×2 (\"halve blended cost\") is a Haiku-everything fantasy that survives only as the bulk-routine-fan-out ceiling — the honest range is ×1.1 (uniformly-hard work, little to downshift) to ×1.7 (bulk-routine fan-out). It helps most on mixed workloads with many simple sub-tasks and little on uniformly hard work. Confidence stays low pending per-user calibration against real traces, which would lift it to medium (confidence: low).",
			TokenMultiplier:     1.25, CostMultiplier: 0.8, Confidence: "low",
			Scope:         "Saves on model spend (right-sizes model per task)",
			Blurb:         "Subagents / teams / ultracode pick the optimal model per task importance & budget.",
			Description:   "Subagents, agent teams, and ultracode auto-select the cheapest adequate model per task (importance, simplicity, budget) instead of running everything on the priciest model — routing the routable ~40% slice off Opus, mostly to Sonnet (0.6× Opus) not Haiku. Only that slice moves while the expensive Opus core dominates dollars, so the honest blended effect is ~×1.3 (~23% cut), not the ×2 \"halve everything\" fantasy (which survives only as the bulk-fan-out ceiling). Low-confidence, range ×1.1–×1.7, pending per-user calibration.",
			Placeholder:   "Have subagents, agent teams, and ultracode **automatically choose the optimal model** for each task given its importance, simplicity, and (later) budget — routing simple work off Opus (5/25) down to Sonnet (3/15) or Haiku (1/5) instead of running everything on the most expensive model. Only the **routable slice** (~40% of dollars: routine edits, boilerplate, tests/docs, simple refactors) moves, mostly to **Sonnet (0.6× Opus)** not Haiku, while the expensive Opus core (orchestration, hard reasoning, long-context cache-reads) still dominates dollars. So the honest blended effect is **~×1.3** (~23% cut), not the ×2 \"halve blended cost\" figure — which survives only as the bulk-routine-fan-out ceiling. It helps most on mixed workloads with many simple sub-tasks and little on uniformly hard work. **Low-confidence** (range ×1.1–×1.7), pending per-user calibration against real traces.",
			ActionOptions: commonActions(),
		},
		{
			ID: "claude-codex-deferral", Title: "Claude→Codex deferral (efficient workers)",
			Category: "extended", Rank: 31,
			EffectiveMultiplier: 1.3,
			Formula:             "1/(1 − share×reduction) = 1/(1 − 0.35×0.667) ≈ 1.30; range ×1.15–×1.7 — ×3.36 is codex-utilization's PER-WORK figure, so the honest whole-session value is the slice-diluted ×3.36 (~35% of dollars deferred at ~×3 per-work); Overlap with codex-utilization / model-auto-select",
			Rationale:           "Deferring suitable Claude subagent work to Codex (GPT-5.5) is genuinely cheaper on that work — but ×3.36 is codex-utilization's PER-WORK figure (base price × tokenizer compression × agentic efficiency: the value of Codex on the work you actually give it), and deferral is by definition PARTIAL: a Claude-first driver offloads only some token-heavy, routine sub-work. Applying the full per-work ×3.36 as a whole-session multiplier double-counts the same routing lever — and if codex-utilization (×3.36) were also active, the naive product ×11.3 would come from one underlying mechanism. The honest whole-session value is the slice-diluted ×3.36: 1/(1−0.35×0.667) ≈ ×1.3 (~35% of dollars deferred at ~×3 per-work after coordination overhead), a real ~23% blended cut. It helps most when a Claude-first stack fans out many routine sub-tasks that do not need the top model's quality; it does NOT touch the main Claude orchestrator or the harder work where Opus's SWE-bench-Pro lead matters. Flagged as an Overlap with codex-utilization (and model-auto-select) so the compounding engine counts only the strongest routing lever. Range ×1.15–×1.7; confidence low — it inherits codex-utilization's medium-confidence base economics, but the deferred share and Claude-first coordination overhead are workload-dependent and unmeasured (clearly cheaper vs Sonnet, weaker vs Opus) (confidence: low).",
			TokenMultiplier:     1.3, CostMultiplier: 0.5, Confidence: "low",
			IncompatibleWith: []string{"codex-utilization", "model-auto-select"},
			Scope:            "Saves on routine sub-work (defers to Codex)",
			Blurb:            "Defer Claude subagents to Codex as cheaper, more token-efficient workers.",
			Description:      "Defer suitable Claude subagent work to Codex as efficient workers — more token-efficient and cheaper for comparable quality — so routine sub-work runs cheaper without changing your primary agent. ×3.36 is codex-utilization's per-work figure; deferral is partial, so the honest whole-session value is the slice-diluted ~×1.3 (~35% deferred). Overlaps codex-utilization / model-auto-select (same routing lever), so it does not compound with them. Low-confidence, range ×1.15–×1.7.",
			Placeholder:      "**Defer Claude subagents to Codex** as efficient workers: Codex is more token-efficient and cheaper for comparable quality, so routine sub-work is cheaper without changing your main driver.\n\nThe per-*work* edge is codex-utilization's **×3.36**, but deferral is **partial** — only a slice of dollars is offloaded — so the honest **whole-session** value is the slice-diluted **~×1.3** (~35% deferred at ~×3 per-work; range ×1.15–×1.7). Carrying the full ×3.36 would **double-count** the Codex lever, so this entry is flagged **Overlap** with Codex utilization (and model auto-select) and does not compound with them.\n\n**Caveat:** the cheaper / more-efficient framing is a **low-confidence, caveated estimate** (clearly cheaper vs Sonnet, weaker vs Opus per SWE-bench Pro; see also Codex utilization).",
			ActionOptions:    commonActions(),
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
	// Route through safeio.ConfigPath for consistency with the rest of the tool's
	// config-dir policy (functionally identical to the old os.Getenv path).
	path, err := safeio.ConfigPath("catalog.json")
	if err != nil {
		return ""
	}
	return path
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

	// LOCALLY AUTHORED recommendations merge FIRST, through the same neutral Upsert
	// seam catalog.json uses: a new authored ID is ADDED, and a power user's
	// catalog.json (merged below) can still OVERRIDE it. So authored recs simply
	// appear downstream (recs/compare/projection) with no engine change
	// (VAL-MENU-REG-001). A malformed store is skipped, never failing the catalog.
	if store, err := usercatalog.Load(); err == nil {
		for _, rec := range store.Recommendations {
			_ = r.Upsert(rec)
		}
	}

	if path == "" {
		return r, nil
	}
	data, err := safeio.ReadFile(path)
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
