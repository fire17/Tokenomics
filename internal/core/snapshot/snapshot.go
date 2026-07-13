package snapshot

import (
	"bytes"
	"encoding/json"
	"math"
	"time"
)

// SchemaVersion identifies the snapshot JSON contract version. Bump it when the
// JSON shape changes in a way a frontend must notice.
const SchemaVersion = "1"

// Snapshot is the one typed value assembled by the core engine and consumed by
// all frontends. Field order is fixed; combined with sorted map keys in
// encoding/json this yields deterministic JSON.
type Snapshot struct {
	SchemaVersion string         `json:"schema_version"`
	GeneratedAt   time.Time      `json:"generated_at"`
	System        SystemInfo     `json:"system"`
	Harnesses     []HarnessUsage `json:"harnesses"`
	Windows       UsageWindows   `json:"windows"`
	Savings       Savings        `json:"savings"`
	Rating        Rating         `json:"rating"`
	Detection     Detection      `json:"detection"`
	DailyDrivers  DailyDrivers   `json:"daily_drivers"`
	DailySeries   []DailyPoint   `json:"daily_series,omitempty"`
	Catalog       []CatalogEntry `json:"catalog"`
	// NextBestAction and WastedPct are the two DERIVED bottom-line economics
	// metrics the frontend's 3-mode bottom line renders. They are computed in
	// engine.Assemble from the catalog + measured spend (never hardcoded), so a
	// frontend only reads them. Both degrade to their honest zero state (empty
	// action / 0% wasted) when there is no usage or nothing left to activate.
	NextBestAction NextBestAction `json:"next_best_action"`
	WastedPct      float64        `json:"wasted_pct"`
}

// NextBestAction is the single NOT-yet-active recommendation that, if activated
// on top of the currently-active set, is projected to yield the largest monthly
// dollar gain — the one lever the bottom line should nudge the user toward next.
//
// It is derived (VAL-ECON-002 seam): every catalog recommendation is scored as
// "activate this on top of what is already active" through the compounding
// tokenomics multiplier, and the winner is the candidate with the highest
// resulting multiplier (monthly-$ gain is monotonic in that multiplier for a
// fixed baseline). All fields are zero-valued ("" / 0) when there is no usage
// yet or every recommendation is already active — an honest "nothing to suggest"
// state, never a fabricated action.
type NextBestAction struct {
	// RecKey/RecName are the winning recommendation's catalog ID and title.
	RecKey  string `json:"rec_key"`
	RecName string `json:"rec_name"`
	// ProjectedMultiplier is the compounding tokenomics multiplier of the current
	// active set WITH this recommendation activated (baseline ×1). It is ≥ the
	// current multiplier.
	ProjectedMultiplier float64 `json:"projected_multiplier"`
	// ProjectedMonthlyUSDGain is the projected reduction in monthly spend from
	// activating this recommendation: monthly_list_price_spend × (1 −
	// current_multiplier ÷ projected_multiplier). It is 0 when there is no
	// measured monthly spend (the multiplier still rises, but the gain cannot be
	// priced) and is bounded by the monthly spend.
	ProjectedMonthlyUSDGain float64 `json:"projected_monthly_usd_gain"`
}

// DailyPoint is one calendar day of the trailing daily usage series: the day
// (YYYY-MM-DD, UTC), its total token volume, and its priced cost. The series is a
// fixed-length trailing window (oldest→newest) so a frontend can render a
// sparkline directly; days with no usage are present with zero values, so the
// series length is stable and the timeline has no gaps. It is derived from the
// same parsed records as the windows — the core computes it; frontends only draw.
type DailyPoint struct {
	Date    string  `json:"date"`
	Tokens  int64   `json:"tokens"`
	CostUSD float64 `json:"cost_usd"`
}

// RankedDriver is one entry of a core-ranked "daily driver" list: the model
// name or effort level, the aggregated cross-harness token volume it was ranked
// by, and its 1-based rank. Order is the core's (VAL-RANK-CORE-001); frontends
// surface it verbatim without re-ranking.
type RankedDriver struct {
	Key         string `json:"key"`
	TotalTokens int64  `json:"total_tokens"`
	Rank        int    `json:"rank"`
}

// DailyDrivers carries the core-ranked models and effort levels aggregated
// across every harness, ordered by what was actually used (descending volume).
// The first-run questionnaire presents these ranked lists for selection so the
// user picks from what was really found (VAL-QA-RANK-001); the dashboard may
// also surface them.
type DailyDrivers struct {
	Models  []RankedDriver `json:"models"`
	Efforts []RankedDriver `json:"efforts"`
}

// SystemInfo carries host/system facts shown in the dashboard info panel.
type SystemInfo struct {
	OS          string `json:"os"`
	Arch        string `json:"arch"`
	Hostname    string `json:"hostname"`
	ToolVersion string `json:"tool_version"`
	GoVersion   string `json:"go_version"`
}

// TokenTotals is a per-type token tally reused across usage views.
type TokenTotals struct {
	InputTokens         int64 `json:"input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	CacheReadTokens     int64 `json:"cache_read_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_tokens"`
	TotalTokens         int64 `json:"total_tokens"`
}

// ModelUsage is per-model usage within a harness.
type ModelUsage struct {
	Model   string      `json:"model"`
	Effort  string      `json:"effort,omitempty"`
	Tokens  TokenTotals `json:"tokens"`
	CostUSD float64     `json:"cost_usd"`
}

// HarnessUsage is per-harness usage plus detection facts (present, version,
// resolved path, plan, auth mode).
type HarnessUsage struct {
	Name     string       `json:"name"`
	Present  bool         `json:"present"`
	Version  string       `json:"version,omitempty"`
	Path     string       `json:"path,omitempty"`
	Plan     string       `json:"plan,omitempty"`
	AuthMode string       `json:"auth_mode,omitempty"`
	Models   []ModelUsage `json:"models"`
	Totals   TokenTotals  `json:"totals"`
	CostUSD  float64      `json:"cost_usd"`
}

// WindowSummary is the aggregate for one time window.
type WindowSummary struct {
	Tokens  TokenTotals `json:"tokens"`
	CostUSD float64     `json:"cost_usd"`
}

// UsageWindows holds the 1D/1W/1M/Total rollups shown in the usage panel.
type UsageWindows struct {
	Day   WindowSummary `json:"day"`
	Week  WindowSummary `json:"week"`
	Month WindowSummary `json:"month"`
	Total WindowSummary `json:"total"`
}

// Savings carries the economic savings figures. PlanSubsidyMultiplier is
// computed live from real usage (never hardcoded as "40x") per AGENTS.md;
// configurable/low-confidence figures are named in Estimates and explained in
// Caveats (VAL-CLAIMS-001).
type Savings struct {
	CacheUSD              float64 `json:"cache_usd"`
	PlanSubsidyMultiplier float64 `json:"plan_subsidy_multiplier"`
	// SubsidizedUSD / SubsidizedTokens quantify the flat-plan subsidy (#27): on a
	// subscription plan (e.g. Claude Max) the plan-covered usage would cost real $
	// at API list prices, but is covered by the flat fee — so the value above the
	// fee is effectively FREE. SubsidizedUSD = max(0, api_list_value_of_plan_covered_usage
	// − prorated_plan_fee); SubsidizedTokens is the plan-covered token count scaled
	// by that free-value share. Both are computed LIVE from real usage (never a
	// hardcoded figure) and are 0 when no subsidized plan is detected or the usage
	// value is still below the flat fee (VAL-CLAIMS-001).
	SubsidizedUSD    float64 `json:"subsidized_usd"`
	SubsidizedTokens int64   `json:"subsidized_tokens"`
	ModelSwapUSD     float64 `json:"model_swap_usd"`
	CompactionUSD    float64 `json:"compaction_usd"`
	CompactionPct    float64 `json:"compaction_pct"`
	// TokensSaved is the measured count of tokens served from cache (i.e. not
	// reprocessed at full input price), and TokensSavedPct expresses it as a
	// share of all processed tokens. These give the display layer the raw-number
	// and percentage views of savings alongside the dollar figures (VAL-UI-DASH-003).
	TokensSaved    int64   `json:"tokens_saved"`
	TokensSavedPct float64 `json:"tokens_saved_pct"`
	TotalUSD       float64 `json:"total_usd"`
	// UnpricedModels lists the model names present in the measured usage that the
	// pricing catalog has NO entry for, so their real tokens contribute $0 to every
	// cost/savings figure above. It is the honest counterpart to a NEW model showing
	// live tokens but silent $0 cost: the display layer surfaces a caveat naming
	// these models (a fresh Claude/Codex model lands here until economics.json gains
	// its price row). Sorted + deduped by the core (economics.CostBreakdown.Unpriced);
	// omitempty keeps the JSON clean when every used model is priced.
	UnpricedModels []string `json:"unpriced_models,omitempty"`
	// Estimates names the figures that are configurable estimates rather than
	// realized/measured savings — the display layer flags these with a caveat.
	Estimates []string `json:"estimates,omitempty"`
	Caveats   []string `json:"caveats"`
}

// RatingComponent is one weighted line of the optimization rubric.
type RatingComponent struct {
	Name   string  `json:"name"`
	Weight float64 `json:"weight"`
	Score  float64 `json:"score"`
}

// Rating is the optimization rating (0-100 → A–F) plus the compounding
// tokenomics multiplier (baseline ×1) computed from the active-method set.
type Rating struct {
	Score                int               `json:"score"`
	Grade                string            `json:"grade"`
	TokenomicsMultiplier float64           `json:"tokenomics_multiplier"`
	Components           []RatingComponent `json:"components"`
}

// MethodStatus is the detection state of one optimization method/tool. Present
// drives green styling and must be detection-driven, never falsely green.
type MethodStatus struct {
	ID         string `json:"id"`
	Label      string `json:"label"`
	Present    bool   `json:"present"`
	Confidence string `json:"confidence"`
	Note       string `json:"note,omitempty"`
}

// Detection holds auth/plan detection and per-method presence.
type Detection struct {
	AuthMode       string         `json:"auth_mode"`
	PlanConfidence string         `json:"plan_confidence"`
	Methods        []MethodStatus `json:"methods"`
}

// CatalogEntry is one recommendation as projected into the snapshot, carrying
// the forward-looking token/cost multipliers and action-options list, plus the
// presentation text the menu/detail frontend renders: a one-line Blurb for the
// menu row and a longer Placeholder markdown body (the item's vision key points)
// shown when an action is opened (VAL-MENU-DETAIL-001). Present drives the
// detection-green styling (VAL-MENU-GREEN-001).
type CatalogEntry struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Category   string `json:"category"`
	Present    bool   `json:"present"`
	Confidence string `json:"confidence,omitempty"`
	// EffectiveMultiplier is THE per-recommendation tokenomics multiplier the
	// frontend shows AND the compounding engine uses (VAL-ECON-002): tokens-per-
	// dollar of value, higher is better, baseline ×1. Formula/Rationale carry the
	// saved derivation and one-line "why" for the detail view and status bar.
	// TokenMultiplier/CostMultiplier remain for back-compat and the cost view.
	EffectiveMultiplier float64  `json:"effective_multiplier,omitempty"`
	Formula             string   `json:"formula,omitempty"`
	Rationale           string   `json:"rationale,omitempty"`
	TokenMultiplier     float64  `json:"token_multiplier"`
	CostMultiplier      float64  `json:"cost_multiplier"`
	ActionOptions       []string `json:"action_options"`
	Blurb               string   `json:"blurb,omitempty"`
	Placeholder         string   `json:"placeholder,omitempty"`
	// Scope is the short display one-liner naming WHAT the saving applies to
	// (e.g. "Saves on all code lookups (replaces grep/find)") — catalog data, so
	// it stays user-editable. SavingsPct is the token-saving PERCENTAGE the
	// multiplier implies, carried into the JSON contract at mapping time so a
	// headless consumer reads it without re-deriving; it is the frozen output of
	// SavingsPercent() (the SINGLE derivation, computed from EffectiveMult(),
	// never hand-typed). omitempty keeps both clean for entries lacking a scope
	// or at the ×1 baseline (0% saving).
	Scope      string `json:"scope,omitempty"`
	SavingsPct int    `json:"savings_percent,omitempty"`
	// IncompatibleWith lists the IDs of recommendations this entry does not
	// compound with (overlap / diminishing returns / incompatibility). It carries
	// the catalog's pairwise-interaction data into the snapshot so a frontend can
	// score any on/off recommendation set through the same compounding-multiplier
	// seam the engine uses (VAL-ECON-002) — e.g. the side-by-side comparison view
	// (VAL-COMPARE-002) honoring flagged pairs. It is catalog data, so it stays
	// user-editable without any logic change.
	IncompatibleWith []string `json:"incompatible_with,omitempty"`

	// --- Detection honesty (additive, forward-tolerant; SchemaVersion stays "1") --
	// Unprobeable reports that NO detection probe ran for this rec, so Present=false
	// means "nothing looked", NOT "proven absent". It is the difference between an
	// unproven and a proven absence, and it exists so no consumer renders the former
	// as the latter (today: the placeholder method rec `0shot-distilation`, which
	// detect.Methods never evaluates). UnprobedReason carries detect's stated why.
	// Both omitempty: a normally-probed rec adds zero bytes to the JSON.
	Unprobeable    bool   `json:"unprobeable,omitempty"`
	UnprobedReason string `json:"unprobed_reason,omitempty"`

	// --- Authored-recommendation fields (LOCAL RECOMMENDATION AUTHORING) ------
	// These mirror the new registry.Recommendation fields so a locally-authored rec
	// carries its full detail into the snapshot for any frontend to render. Source
	// badges provenance ("authored"); the multiplier BAND (Min/Max) is display/
	// uncertainty only and is NEVER used by the compounding engine.
	URL           string  `json:"url,omitempty"`
	UseCase       string  `json:"use_case,omitempty"`
	MultiplierMin float64 `json:"multiplier_min,omitempty"`
	MultiplierMax float64 `json:"multiplier_max,omitempty"`
	// Setup is the snapshot's only map-typed field; JSON byte-determinism
	// (VAL-SNAPSHOT-001) still holds because encoding/json emits map keys in
	// sorted order — see the package doc and the richSample determinism test.
	Setup  map[string]HarnessSetup `json:"setup,omitempty"`
	Source string                  `json:"source,omitempty"`

	// --- Sectioned economics (additive snapshot-v2, forward-tolerant) ---------
	// The structured decomposition of a built-in rec (the authoritative econ model,
	// internal/core/econ): Plane (consumption|price|quality), Provenance
	// (assumed|vendor-claimed|measured), Sections (per-section remaining-fraction
	// r-band map, the Platonic Context Bar the what-if hero renders), and an
	// optional whole-bar Quality yield band. ALL omitempty: only built-in recs
	// carry them, and a v1 reader ignores unknown fields (forward-tolerance), so
	// SchemaVersion stays "1" (ADR-M2 — no bump). snapshot is a leaf, so Band is
	// mirrored here rather than imported from econ. The point EffectiveMultiplier
	// above and this decomposition are two views of the same rec.
	Plane      string          `json:"plane,omitempty"`
	Provenance string          `json:"provenance,omitempty"`
	Sections   map[string]Band `json:"sections,omitempty"`
	Quality    *Band           `json:"quality,omitempty"`
}

// Band mirrors econ.Band in the snapshot contract: an opt/real/proven interval of
// remaining-fractions (or, for a Quality band, yield multipliers q≥1 stored
// directly). Deterministic field order keeps VAL-SNAPSHOT-001 byte-determinism.
type Band struct {
	Optimistic float64 `json:"optimistic"`
	Realistic  float64 `json:"realistic"`
	Proven     float64 `json:"proven"`
}

// HarnessSetup mirrors registry.HarnessSetup in the snapshot contract: a rec's
// per-harness install/prep/activate scripts + skills, carried as DATA/text only
// (NOT executed this mission — AGENTS.md hard rule #3). snapshot is a leaf
// package (VAL-ARCH-001), so it mirrors the type rather than importing registry.
type HarnessSetup struct {
	Install  string   `json:"install,omitempty"`
	Prep     string   `json:"prep,omitempty"`
	Activate string   `json:"activate,omitempty"`
	Skills   []string `json:"skills,omitempty"`
}

// EffectiveMult returns the per-recommendation tokenomics multiplier used for
// display and compounding: EffectiveMultiplier when set (>0), else the legacy
// TokenMultiplier, else the ×1 baseline. The fallback keeps entries that carry
// only TokenMultiplier (e.g. a user catalog file) working unchanged.
func (e CatalogEntry) EffectiveMult() float64 {
	switch {
	case e.EffectiveMultiplier > 0:
		return e.EffectiveMultiplier
	case e.TokenMultiplier > 0:
		return e.TokenMultiplier
	default:
		return 1.0
	}
}

// SavingsPercent is the SINGLE derivation of the token-saving percentage a
// recommendation's multiplier implies — computed programmatically from
// EffectiveMult(), never hand-typed. savings = (1 − 1/M) × 100, rounded to the
// nearest whole percent; a multiplier at or below the ×1 baseline saves nothing,
// so it returns 0 (×1.5 → 33, ×2 → 50, ×4 → 75, ×10 → 90). Every frontend reads
// the number from here (or from the SavingsPct field this populates at mapping
// time), so the formula lives in exactly one place.
func (e CatalogEntry) SavingsPercent() int {
	m := e.EffectiveMult()
	if m <= 1 {
		return 0
	}
	return int(math.Round((1 - 1/m) * 100))
}

// JSON returns the deterministic, indented JSON encoding of the snapshot — the
// stable contract consumed by the headless entrypoint and any external frontend.
func (s Snapshot) JSON() ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(s); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// Parse decodes a snapshot from its JSON contract form.
func Parse(data []byte) (Snapshot, error) {
	var s Snapshot
	if err := json.Unmarshal(data, &s); err != nil {
		return Snapshot{}, err
	}
	return s, nil
}
