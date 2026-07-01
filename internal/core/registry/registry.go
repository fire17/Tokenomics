// Package registry defines the open-closed seams of the Tokenomics core
// engine: harness providers, data providers, and the recommendation catalog
// are all interface/registry based (VAL-ARCH-004). A new harness, data source,
// or recommendation is added by registering an implementation or data row —
// without editing any existing provider.
//
// This is a core engine package (VAL-ARCH-001): it imports only the standard
// library and never a presentation/TUI package.
package registry

import (
	"context"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// ---------------------------------------------------------------------------
// Harness providers
// ---------------------------------------------------------------------------

// HarnessDetection is what a HarnessProvider reports about an installed
// harness. Real population lands in the detection milestone; scaffold
// providers return a zero value (Present=false).
type HarnessDetection struct {
	Present bool   `json:"present"`
	Version string `json:"version,omitempty"`
	Plan    string `json:"plan,omitempty"`
}

// HarnessProvider abstracts one supported harness (Claude Code, Codex, ...).
// Adding a harness = implement this and Register it; existing providers and
// callers are untouched.
type HarnessProvider interface {
	ID() string
	DisplayName() string
	// Detect reports installation/version/plan facts. It must never panic and
	// should degrade to a zero HarnessDetection rather than error when the
	// harness is simply absent.
	Detect(ctx context.Context) (HarnessDetection, error)
}

// HarnessRegistry is a concurrency-safe set of HarnessProviders keyed by ID.
type HarnessRegistry struct {
	mu    sync.RWMutex
	items map[string]HarnessProvider
}

// NewHarnessRegistry returns an empty registry.
func NewHarnessRegistry() *HarnessRegistry {
	return &HarnessRegistry{items: map[string]HarnessProvider{}}
}

// Register adds p. It errors on a duplicate ID so that adding a harness never
// silently shadows an existing one.
func (r *HarnessRegistry) Register(p HarnessProvider) error {
	if p == nil {
		return fmt.Errorf("registry: nil harness provider")
	}
	id := p.ID()
	if id == "" {
		return fmt.Errorf("registry: harness provider has empty ID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.items[id]; dup {
		return fmt.Errorf("registry: harness %q already registered", id)
	}
	r.items[id] = p
	return nil
}

// Get returns the provider registered under id.
func (r *HarnessRegistry) Get(id string) (HarnessProvider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.items[id]
	return p, ok
}

// List returns all providers sorted by ID for deterministic ordering.
func (r *HarnessRegistry) List() []HarnessProvider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]HarnessProvider, 0, len(r.items))
	for _, p := range r.items {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// Len reports the number of registered providers.
func (r *HarnessRegistry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.items)
}

// ---------------------------------------------------------------------------
// Data providers
// ---------------------------------------------------------------------------

// Query bounds a usage request to a time window. A zero Since/Until means
// unbounded on that side.
type Query struct {
	Since time.Time
	Until time.Time
}

// UsageRecord is one provider-agnostic, normalized usage row — the handoff type
// every DataProvider yields. Cost is computed elsewhere from the config price
// table; providers only report tokens.
//
// Category semantics differ by harness and are preserved as reported, never
// forced into a single additive model:
//   - Claude: InputTokens, OutputTokens, CacheReadTokens and CacheCreationTokens
//     are DISJOINT; TotalTokens == their sum. The 5m/1h split further partitions
//     CacheCreationTokens.
//   - Codex: CacheReadTokens (cached_input) is a SUBSET of InputTokens and
//     ReasoningTokens is a SUBSET of OutputTokens; TotalTokens is the API's
//     cumulative total (input+output). Consumers use TotalTokens for "total" and
//     the category fields for the breakdown — do not re-sum categories for Codex.
type UsageRecord struct {
	Harness               string    `json:"harness"`
	Model                 string    `json:"model"`
	Effort                string    `json:"effort,omitempty"`
	ServiceTier           string    `json:"service_tier,omitempty"`
	Speed                 string    `json:"speed,omitempty"`
	Timestamp             time.Time `json:"timestamp"`
	Sidechain             bool      `json:"sidechain,omitempty"`
	InputTokens           int64     `json:"input_tokens"`
	OutputTokens          int64     `json:"output_tokens"`
	CacheReadTokens       int64     `json:"cache_read_tokens"`
	CacheCreationTokens   int64     `json:"cache_creation_tokens"`
	CacheCreation5mTokens int64     `json:"cache_creation_5m_tokens,omitempty"`
	CacheCreation1hTokens int64     `json:"cache_creation_1h_tokens,omitempty"`
	ReasoningTokens       int64     `json:"reasoning_tokens,omitempty"`
	TotalTokens           int64     `json:"total_tokens"`
}

// UsageResult is the output of a DataProvider query.
type UsageResult struct {
	Records []UsageRecord `json:"records"`
}

// DataProvider abstracts a source of usage data (native log parser, ccusage,
// ...). Adding a source = implement this and Register it.
type DataProvider interface {
	ID() string
	DisplayName() string
	// Available reports whether this provider can serve data on this machine
	// right now (e.g. ccusage installed). It must not panic.
	Available(ctx context.Context) bool
	// Usage returns usage records for the query window. Scaffold providers
	// return an empty result; real parsing lands in the ingestion milestone.
	Usage(ctx context.Context, q Query) (UsageResult, error)
}

// DataRegistry is a concurrency-safe set of DataProviders keyed by ID.
type DataRegistry struct {
	mu    sync.RWMutex
	items map[string]DataProvider
}

// NewDataRegistry returns an empty registry.
func NewDataRegistry() *DataRegistry {
	return &DataRegistry{items: map[string]DataProvider{}}
}

// Register adds p, erroring on duplicate ID.
func (r *DataRegistry) Register(p DataProvider) error {
	if p == nil {
		return fmt.Errorf("registry: nil data provider")
	}
	id := p.ID()
	if id == "" {
		return fmt.Errorf("registry: data provider has empty ID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.items[id]; dup {
		return fmt.Errorf("registry: data provider %q already registered", id)
	}
	r.items[id] = p
	return nil
}

// Get returns the provider registered under id.
func (r *DataRegistry) Get(id string) (DataProvider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.items[id]
	return p, ok
}

// List returns all providers sorted by ID.
func (r *DataRegistry) List() []DataProvider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]DataProvider, 0, len(r.items))
	for _, p := range r.items {
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// Len reports the number of registered providers.
func (r *DataRegistry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.items)
}

// ---------------------------------------------------------------------------
// Recommendation catalog
// ---------------------------------------------------------------------------

// Recommendation is one catalog entry. It carries the forward-looking token/
// cost multipliers and an action-options list (VAL-MENU-REG-001 seam) plus a
// pairwise non-compounding list consumed by the multiplier engine
// (VAL-ECON-002 seam). Entries are data, so the catalog is user-editable and
// extensible without code changes.
//
// The presentation fields — Title, Blurb, Placeholder — carry everything a
// frontend needs to render the menu row and the recommendation-detail view: a
// one-line Blurb for the menu, and a longer Placeholder markdown body (the
// item's vision key points) shown when an action is opened (VAL-MENU-DETAIL-001).
// Detection is decided by the detect package from the entry's Category/ID; the
// signature parameters live in that package's signature table.
type Recommendation struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Category string `json:"category"`
	Rank     int    `json:"rank"`
	// EffectiveMultiplier is THE per-recommendation tokenomics multiplier used for
	// display AND compounding (VAL-ECON-002): tokens-per-dollar of value, higher is
	// better, baseline ×1. It supersedes TokenMultiplier as the headline figure.
	// Formula records how it is derived and Rationale the one-line "why". The legacy
	// TokenMultiplier/CostMultiplier fields are retained for back-compat and the
	// cost view. EffectiveMult() applies the fallback when a (user) entry sets only
	// TokenMultiplier.
	EffectiveMultiplier float64  `json:"effective_multiplier,omitempty"`
	Formula             string   `json:"formula,omitempty"`
	Rationale           string   `json:"rationale,omitempty"`
	TokenMultiplier     float64  `json:"token_multiplier"`
	CostMultiplier      float64  `json:"cost_multiplier"`
	ActionOptions       []string `json:"action_options"`
	Description         string   `json:"description"`
	Blurb               string   `json:"blurb,omitempty"`
	Placeholder         string   `json:"placeholder,omitempty"`
	Confidence          string   `json:"confidence,omitempty"`
	IncompatibleWith    []string `json:"incompatible_with,omitempty"`

	// --- Authored-recommendation fields (LOCAL RECOMMENDATION AUTHORING) ------
	// These extend the pure-data recommendation so a dev can draft a full new rec
	// that flows through the whole pipeline (recs/compare/projection) with no
	// engine change. They are all JSON-optional so existing/seeded entries and
	// user catalog.json files are unaffected.

	// URL is the rec's home/docs link (validated with net/url when set).
	URL string `json:"url,omitempty"`
	// UseCase is the "when to reach for this" note surfaced alongside Description.
	UseCase string `json:"use_case,omitempty"`
	// MultiplierMin/MultiplierMax are the low/high uncertainty BAND around the point
	// EffectiveMultiplier (mirrors "range ×1.1–×1.7" prose, now structured). The band
	// is DISPLAY/uncertainty only — compounding NEVER uses it, only EffectiveMultiplier
	// — so the economics stay deterministic. A single value leaves both unset (or
	// ==Effective); a range requires Min<=Effective<=Max.
	MultiplierMin float64 `json:"multiplier_min,omitempty"`
	MultiplierMax float64 `json:"multiplier_max,omitempty"`
	// Setup is the per-harness install/prep/activate scripts + skills, keyed by
	// harness id ("claude","codex" — the providers.DefaultHarnesses vocabulary).
	// Scripts are stored as DATA/text only and are NOT executed this mission
	// (AGENTS.md hard rule #3); this is the seam real actions plug into later.
	Setup map[string]HarnessSetup `json:"setup,omitempty"`
	// Source is the provenance badge: "authored" for user-drafted recs (vs
	// empty/"default" for the shipped catalog), so the UI can badge them and a
	// future enterprise-suggestion feeder can filter them.
	Source string `json:"source,omitempty"`
}

// HarnessSetup carries a recommendation's per-harness setup as DATA/text only.
// It is NOT executed this mission (AGENTS.md hard rule #3, descriptive text
// only) — it is the seam a real install/prep/activate plugs into later.
type HarnessSetup struct {
	Install  string   `json:"install,omitempty"`
	Prep     string   `json:"prep,omitempty"`
	Activate string   `json:"activate,omitempty"`
	Skills   []string `json:"skills,omitempty"`
}

// slugRe matches a well-formed id slug: lowercase alphanumerics separated by
// single dashes (no leading/trailing/double dashes).
var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// confidenceLevels is the closed set of allowed Confidence values.
var confidenceLevels = map[string]bool{"low": true, "medium": true, "high": true}

// Slugify derives an id slug from a title: lowercase, non-alphanumerics folded to
// dashes, collapsed and trimmed. It is the ID an authored recommendation gets
// from its Title.
func Slugify(s string) string {
	var b strings.Builder
	prevDash := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9'):
			b.WriteRune(r)
			prevDash = false
		default:
			if !prevDash {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	return strings.Trim(b.String(), "-")
}

// NormalizeAuthored fills the defaults an authored recommendation may omit: a
// slug ID derived from the Title, Category "authored", Confidence "low" (an
// authored estimate is low-confidence until calibrated), and a high Rank (100)
// so authored recs sort AFTER the seeded biggest-savings-first block. It never
// overwrites a value the author set. It runs before Validate.
func (r *Recommendation) NormalizeAuthored() {
	if r.ID == "" {
		r.ID = Slugify(r.Title)
	}
	if r.Category == "" {
		r.Category = "authored"
	}
	if r.Confidence == "" {
		r.Confidence = "low"
	}
	if r.Rank == 0 {
		r.Rank = 100
	}
}

// Validate checks that a recommendation is well-formed enough to persist and
// merge (the cheap gate run BEFORE any write). It is core, stdlib-only. Rules:
// ID non-empty + slug-shaped; Title/Description required; EffectiveMultiplier>0;
// a given range requires Min>0, Max>0 and Min<=Effective<=Max (rejecting Min>Max
// or a band that excludes the point); a set URL must parse; Confidence in
// {low,medium,high}. IncompatibleWith existence is intentionally NOT hard-failed
// here (it is a warn, checked against the live catalog by the caller).
func (r Recommendation) Validate() error {
	if r.ID == "" {
		return fmt.Errorf("recommendation: id is required")
	}
	if !slugRe.MatchString(r.ID) {
		return fmt.Errorf("recommendation: id %q must be slug-shaped (lowercase letters, digits, dashes)", r.ID)
	}
	if strings.TrimSpace(r.Title) == "" {
		return fmt.Errorf("recommendation %q: title is required", r.ID)
	}
	if strings.TrimSpace(r.Description) == "" {
		return fmt.Errorf("recommendation %q: description is required", r.ID)
	}
	if r.EffectiveMultiplier <= 0 {
		return fmt.Errorf("recommendation %q: effective multiplier must be > 0", r.ID)
	}
	// A range is "given" when either bound is set; then both must be valid and the
	// point must fall inside the band. Compounding still uses only the point value.
	if r.MultiplierMin != 0 || r.MultiplierMax != 0 {
		if r.MultiplierMin <= 0 || r.MultiplierMax <= 0 {
			return fmt.Errorf("recommendation %q: multiplier range needs both min and max > 0", r.ID)
		}
		if r.MultiplierMin > r.MultiplierMax {
			return fmt.Errorf("recommendation %q: multiplier min (%.3g) exceeds max (%.3g)", r.ID, r.MultiplierMin, r.MultiplierMax)
		}
		if r.EffectiveMultiplier < r.MultiplierMin || r.EffectiveMultiplier > r.MultiplierMax {
			return fmt.Errorf("recommendation %q: effective multiplier %.3g must fall within [%.3g, %.3g]", r.ID, r.EffectiveMultiplier, r.MultiplierMin, r.MultiplierMax)
		}
	}
	if r.URL != "" {
		if _, err := url.Parse(r.URL); err != nil {
			return fmt.Errorf("recommendation %q: invalid url: %w", r.ID, err)
		}
	}
	if r.Confidence != "" && !confidenceLevels[r.Confidence] {
		return fmt.Errorf("recommendation %q: confidence %q must be one of low/medium/high", r.ID, r.Confidence)
	}
	return nil
}

// EffectiveMult returns the per-recommendation tokenomics multiplier used for
// display and compounding: EffectiveMultiplier when set (>0), else the legacy
// TokenMultiplier, else the ×1 baseline. The fallback keeps older/user catalog
// entries that only set TokenMultiplier working with no change.
func (r Recommendation) EffectiveMult() float64 {
	switch {
	case r.EffectiveMultiplier > 0:
		return r.EffectiveMultiplier
	case r.TokenMultiplier > 0:
		return r.TokenMultiplier
	default:
		return 1.0
	}
}

// CatalogRegistry is a concurrency-safe set of Recommendations keyed by ID.
type CatalogRegistry struct {
	mu    sync.RWMutex
	items map[string]Recommendation
}

// NewCatalogRegistry returns an empty catalog.
func NewCatalogRegistry() *CatalogRegistry {
	return &CatalogRegistry{items: map[string]Recommendation{}}
}

// Register adds rec, erroring on duplicate ID.
func (r *CatalogRegistry) Register(rec Recommendation) error {
	if rec.ID == "" {
		return fmt.Errorf("registry: recommendation has empty ID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, dup := r.items[rec.ID]; dup {
		return fmt.Errorf("registry: recommendation %q already registered", rec.ID)
	}
	r.items[rec.ID] = rec
	return nil
}

// Upsert adds rec, or replaces an existing entry with the same ID. Unlike
// Register it never errors on a duplicate — it is how a user-editable catalog
// source adds new entries or overrides a default entry's fields/multipliers
// (VAL-MENU-REG-001) without any logic change.
func (r *CatalogRegistry) Upsert(rec Recommendation) error {
	if rec.ID == "" {
		return fmt.Errorf("registry: recommendation has empty ID")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.items[rec.ID] = rec
	return nil
}

// Get returns the recommendation registered under id.
func (r *CatalogRegistry) Get(id string) (Recommendation, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	rec, ok := r.items[id]
	return rec, ok
}

// List returns all recommendations sorted by Rank then ID, preserving the
// biggest-savings-first menu ordering.
func (r *CatalogRegistry) List() []Recommendation {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]Recommendation, 0, len(r.items))
	for _, rec := range r.items {
		out = append(out, rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Rank != out[j].Rank {
			return out[i].Rank < out[j].Rank
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Len reports the number of registered recommendations.
func (r *CatalogRegistry) Len() int {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return len(r.items)
}
