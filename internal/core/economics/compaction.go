package economics

// This file adds a small, ADDITIVE savings seam for the /autocompact skill
// (AutoCompact/skill): estimating the tokens and dollars of accumulated
// context-reprocessing cost avoided by triggering Claude Code's NATIVE
// auto-compaction EARLY — when the context window is only capPct% full — instead
// of letting it grow to near-full. capPct is exactly the value the skill writes
// into CLAUDE_AUTOCOMPACT_PCT_OVERRIDE (compaction fires when currentTokens ≥
// pct% of the window). The estimator REUSES the existing savings engine's
// cache-creation cost basis (compactionCreationCostUSD, shared with
// CompactionSavingsUSD) rather than forking the pricing logic; it only adds the
// cap→fraction curve on top.
//
// These are CONFIGURABLE ESTIMATES surfaced with a caveat, never asserted claims
// (VAL-CLAIMS-001): they are computed from real usage and respond to inputs.

import (
	"math"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/registry"
)

// referenceHorizonTurns is the long-session turn count used to model how the
// per-turn context-reprocessing cost accumulates. The auto-compaction rationale
// (docs/multiplier-rationale.md) derives the calibrated headline ×3.67 from a
// 10-turn horizon compacted at the halfway point: retained cost =
// Σ(1..5)/Σ(1..10) = 15/55, so savings ≈ 1 − 15/55 ≈ 0.727 (>70%) and the
// tokenomics multiplier = 55/15 ≈ 3.67. CompactionRetainedFraction is the
// continuous form of that triangular-number ratio, so at capPct=50 it reproduces
// the catalog's calibrated anchor EXACTLY (retained 3/11, multiplier 11/3).
const referenceHorizonTurns = 10.0

// clampCapFraction maps capPct (the CLAUDE_AUTOCOMPACT_PCT_OVERRIDE percentage)
// to a window-fill fraction in [0,1]. Values outside CC's honoured 0<pct≤100
// range are clamped: ≤0 → 0 (compact immediately), >100 → 1 (never compact
// early). The clamp keeps the estimator total on any input rather than emitting
// a nonsensical negative/over-unity fraction.
func clampCapFraction(capPct float64) float64 {
	f := capPct / 100.0
	if f < 0 {
		return 0
	}
	if f > 1 {
		return 1
	}
	return f
}

// CompactionRetainedFraction estimates the SHARE of a long session's accumulated
// context-reprocessing cost that STILL remains when native auto-compaction is
// triggered at capPct% of the model window. Per-turn context cost stacks like
// the triangular numbers, so over a reference horizon of N turns, capping at
// fraction f = capPct/100 retains
//
//	retained(f) = fN·(fN+1) / ( N·(N+1) )
//
// the continuous form of the doc's Σ(1..fN)/Σ(1..N). It is 0 at capPct=0
// (compact immediately, nothing retained), exactly 3/11 at capPct=50
// (reproducing the calibrated ×3.67 anchor), and 1 at capPct=100 (no early
// compaction ⇒ full cost retained). Monotonically increasing in capPct.
func CompactionRetainedFraction(capPct float64) float64 {
	k := clampCapFraction(capPct) * referenceHorizonTurns
	return k * (k + 1) / (referenceHorizonTurns * (referenceHorizonTurns + 1))
}

// CompactionSavingsFractionAtCap is the estimated share of accumulated context
// cost AVOIDED by capping at capPct% = 1 − CompactionRetainedFraction(capPct).
// It is 1 at capPct=0, ≈0.727 at capPct=50 (the ">70%" long-session figure), and
// 0 at capPct=100. Monotonically DECREASING in capPct (cap earlier ⇒ save more).
func CompactionSavingsFractionAtCap(capPct float64) float64 {
	return 1 - CompactionRetainedFraction(capPct)
}

// CompactionMultiplierAtCap is the tokens-per-dollar multiplier implied by
// capping at capPct% = 1 / retained. At capPct=50 it is 11/3 ≈ 3.67, matching the
// catalog's calibrated auto-compaction EffectiveMultiplier. It returns 0 (not
// +Inf) at capPct≤0, where the model is unbounded and the caller should treat it
// as NA rather than a real figure.
func CompactionMultiplierAtCap(capPct float64) float64 {
	r := CompactionRetainedFraction(capPct)
	if r <= 0 {
		return 0
	}
	return 1 / r
}

// CompactionCapSavings is the estimated saving from triggering native
// auto-compaction at CapPct% of the window instead of near-full: the avoided
// share of accumulated context cost (SavingsFraction), the implied
// tokens-per-dollar Multiplier, and the dollars/tokens of cache-creation
// (context-write) cost that share corresponds to on the supplied usage. USD and
// Tokens are 0 with no usage; every field is a configurable estimate, not an
// asserted claim (VAL-CLAIMS-001).
type CompactionCapSavings struct {
	CapPct          float64 `json:"cap_pct"`
	SavingsFraction float64 `json:"savings_fraction"`
	Multiplier      float64 `json:"multiplier"`
	USD             float64 `json:"usd"`
	Tokens          int64   `json:"tokens"`
}

// EstimateCompactionCapSavings estimates the tokens and dollars saved by capping
// context at capPct% (the /autocompact skill's CLAUDE_AUTOCOMPACT_PCT_OVERRIDE)
// on the supplied usage. It REUSES the savings engine's cache-creation basis —
// the same context-write cost/tokens that CompactionSavingsUSD scores — and
// scales it by the cap-derived fraction, so it never forks the pricing or
// creation-cost logic. It is deterministic and responds to both capPct and the
// usage mix.
func EstimateCompactionCapSavings(cfg config.Config, records []registry.UsageRecord, capPct float64) CompactionCapSavings {
	frac := CompactionSavingsFractionAtCap(capPct)
	return CompactionCapSavings{
		CapPct:          capPct,
		SavingsFraction: frac,
		Multiplier:      CompactionMultiplierAtCap(capPct),
		USD:             compactionCreationCostUSD(cfg, records) * frac,
		Tokens:          int64(math.Round(float64(compactionCreationTokens(records)) * frac)),
	}
}

// compactionCreationTokens sums the cache-CREATION (context-write) tokens across
// records — the token basis the cap estimator scales. It mirrors
// compactionCreationCostUSD's dollar basis via the shared creationUsage helper,
// so tokens and dollars are computed over exactly the same context-write set.
func compactionCreationTokens(records []registry.UsageRecord) int64 {
	var total int64
	for _, r := range records {
		u := creationUsage(r)
		total += u.CacheWrite5mTokens + u.CacheWrite1hTokens
	}
	return total
}
