package config

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"time"
)

// maxConfigBytes bounds how many bytes Parse will read from an economics-config
// document (RES-14, P16). The economics table is small (prices, modifiers, a
// model list); anything larger is a mistake or a hostile oversized document,
// refused with an explicit error rather than read unbounded into memory. The
// 1-byte-over trick (see ParseReader) distinguishes "at the cap" from "over it".
const maxConfigBytes = 4 << 20 // 4 MiB

//go:embed economics.json
var defaultEconomicsJSON []byte

// dateLayout is the calendar-date form used for effective/access dates.
const dateLayout = "2006-01-02"

// Date is a calendar date (no time-of-day, UTC) used for price effective
// dates and provenance access dates. It (un)marshals as "YYYY-MM-DD".
type Date struct{ time.Time }

// NewDate builds a Date at UTC midnight.
func NewDate(year int, month time.Month, day int) Date {
	return Date{time.Date(year, month, day, 0, 0, 0, 0, time.UTC)}
}

// MarshalJSON renders the date as "YYYY-MM-DD".
func (d Date) MarshalJSON() ([]byte, error) {
	return json.Marshal(d.Format(dateLayout))
}

// UnmarshalJSON parses a "YYYY-MM-DD" string into a UTC Date.
func (d *Date) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	t, err := time.Parse(dateLayout, s)
	if err != nil {
		return fmt.Errorf("config: invalid date %q (want YYYY-MM-DD): %w", s, err)
	}
	d.Time = t
	return nil
}

// ModelPrice is one effective-dated per-MTok price row for a model.
type ModelPrice struct {
	Effective           Date    `json:"effective"`
	InputPerMTok        float64 `json:"input_per_mtok"`
	OutputPerMTok       float64 `json:"output_per_mtok"`
	CacheReadPerMTok    float64 `json:"cache_read_per_mtok"`
	CacheWrite5mPerMTok float64 `json:"cache_write_5m_per_mtok"`
	CacheWrite1hPerMTok float64 `json:"cache_write_1h_per_mtok"`
}

// Model is one harness/provider model with an effective-dated price history.
//
// When CreditPriced is true the per-MTok figures in Prices are denominated in
// provider CREDITS (e.g. Codex/GPT: 100 credits = $1), not USD; CostUSD divides
// the credit-denominated cost by CreditsPerUSD to reach USD. USD-priced models
// (Claude) leave it false. This keeps the cost logic a single formula while
// honoring each provider's native pricing unit (VAL-COST-002).
type Model struct {
	Name         string       `json:"name"`
	Provider     string       `json:"provider"`
	CreditPriced bool         `json:"credit_priced,omitempty"`
	Prices       []ModelPrice `json:"prices"`
}

// PriceAt returns the price effective at time t: the row with the latest
// Effective date that is not after t. If t precedes every row, the earliest
// row is returned (best-effort, never panics). ok is false only when the
// model has no price rows at all.
func (m Model) PriceAt(t time.Time) (ModelPrice, bool) {
	if len(m.Prices) == 0 {
		return ModelPrice{}, false
	}
	rows := make([]ModelPrice, len(m.Prices))
	copy(rows, m.Prices)
	sort.Slice(rows, func(i, j int) bool { return rows[i].Effective.Before(rows[j].Effective.Time) })
	chosen := rows[0]
	for _, p := range rows {
		if !p.Effective.After(t) { // Effective <= t
			chosen = p
		} else {
			break
		}
	}
	return chosen, true
}

// Provenance records where the numbers came from and when they were accessed.
type Provenance struct {
	ClaudeSource string `json:"claude_source"`
	CodexSource  string `json:"codex_source"`
	AccessDate   Date   `json:"access_date"`
	Notes        string `json:"notes,omitempty"`
}

// Modifiers are global cost multipliers applied on top of base prices.
type Modifiers struct {
	Batch           float64 `json:"batch"`             // batch API discount, e.g. 0.5 (−50%)
	DataResidencyUS float64 `json:"data_residency_us"` // e.g. 1.1 (+10%)
	FastMode        float64 `json:"fast_mode"`         // e.g. 2.0 for Opus-4.8 fast tier
}

// Config is the full editable economics table.
type Config struct {
	SchemaVersion  string     `json:"schema_version"`
	Provenance     Provenance `json:"provenance"`
	TokenizerRatio float64    `json:"tokenizer_ratio"`
	CreditsPerUSD  float64    `json:"credits_per_usd"`
	// CompactionSavingsFraction is the configurable estimate of the share of
	// context/cache-creation cost avoided when auto-compaction is enabled. It is
	// an ESTIMATE surfaced with a caveat, never an asserted claim (VAL-CLAIMS-001).
	CompactionSavingsFraction float64 `json:"compaction_savings_fraction"`
	// PlanUtilTarget is the plan-subsidy multiplier at which the plan-utilization
	// rating component is considered fully earned (score 100).
	PlanUtilTarget   float64            `json:"plan_util_target"`
	Modifiers        Modifiers          `json:"modifiers"`
	Plans            map[string]float64 `json:"plans"`
	RatingWeights    map[string]float64 `json:"rating_weights"`
	RatingThresholds map[string]float64 `json:"rating_thresholds"`
	Models           []Model            `json:"models"`
}

// Usage is a per-type token tally for one cost computation.
type Usage struct {
	InputTokens        int64
	OutputTokens       int64
	CacheReadTokens    int64
	CacheWrite5mTokens int64
	CacheWrite1hTokens int64
}

// CostOptions toggles the global modifiers for one cost computation.
type CostOptions struct {
	Batch           bool
	DataResidencyUS bool
	FastMode        bool
}

// Parse decodes a Config from its JSON form. It is byte-bounded (see
// ParseReader): a hostile oversized document is refused with an explicit error
// rather than read unbounded. A malformed-but-bounded document returns a parse
// error (callers that want graceful degradation use LoadOrDefault, which falls
// back to the embedded default — never a fabricated multiplier/price).
func Parse(data []byte) (Config, error) {
	return ParseReader(bytes.NewReader(data))
}

// ParseReader is Parse over a stream. It wraps r in an io.LimitReader capped at
// maxConfigBytes so an arbitrarily long input can never be read unbounded
// (RES-14, P16): input beyond the cap is refused with an explicit "too large"
// error rather than silently truncated. Peak allocation is bounded by the byte
// cap regardless of the underlying stream's true length.
func ParseReader(r io.Reader) (Config, error) {
	raw, err := io.ReadAll(io.LimitReader(r, maxConfigBytes+1))
	if err != nil {
		return Config{}, fmt.Errorf("config: read: %w", err)
	}
	if int64(len(raw)) > maxConfigBytes {
		return Config{}, fmt.Errorf("config: document too large (exceeds %d bytes)", maxConfigBytes)
	}
	// Route every load through the migration seam (in-memory only): a newer/
	// unrecognized schema_version is preserved-and-warned, never discarded;
	// garbage falls through to the malformed-document error below.
	migrated, _, mErr := Migrate(raw)
	if mErr != nil {
		return Config{}, mErr
	}
	var c Config
	if err := json.Unmarshal(migrated, &c); err != nil {
		return Config{}, fmt.Errorf("config: parse: %w", err)
	}
	// Stamp the current schema on an unstamped document so a loaded table always
	// reports which contract it satisfies (in memory only — never a disk rewrite).
	if c.SchemaVersion == "" {
		c.SchemaVersion = SchemaVersion
	}
	if err := c.validate(); err != nil {
		return Config{}, err
	}
	return c, nil
}

// validate rejects a structurally-unsound economics table: a declared model with
// no price rows, or any negative per-MTok figure. Prices are hand-maintained, so
// a malformed row is a data error to surface rather than a silently-fabricated $0
// or a negative cost (which would corrupt every savings figure downstream). A zero
// individual figure is allowed — a tier can legitimately be free — but an empty
// Prices slice for a declared model is not. A model-less table (forward-compat
// degradation) has nothing to validate and passes.
func (c Config) validate() error {
	for _, m := range c.Models {
		if len(m.Prices) == 0 {
			return fmt.Errorf("config: model %q has no price rows", m.Name)
		}
		for i, p := range m.Prices {
			for _, f := range []struct {
				name string
				v    float64
			}{
				{"input_per_mtok", p.InputPerMTok},
				{"output_per_mtok", p.OutputPerMTok},
				{"cache_read_per_mtok", p.CacheReadPerMTok},
				{"cache_write_5m_per_mtok", p.CacheWrite5mPerMTok},
				{"cache_write_1h_per_mtok", p.CacheWrite1hPerMTok},
			} {
				if f.v < 0 {
					return fmt.Errorf("config: model %q price row %d has negative %s (%g)", m.Name, i, f.name, f.v)
				}
			}
		}
	}
	return nil
}

// Default returns the embedded default economics table.
func Default() (Config, error) { return Parse(defaultEconomicsJSON) }

// MustDefault returns the embedded default table or panics — for callers that
// treat a malformed embedded default as a build error.
func MustDefault() Config {
	c, err := Default()
	if err != nil {
		panic(err)
	}
	return c
}

// DefaultJSON returns a copy of the raw embedded economics.json bytes.
func DefaultJSON() []byte {
	out := make([]byte, len(defaultEconomicsJSON))
	copy(out, defaultEconomicsJSON)
	return out
}

// UserConfigPath returns the editable override path for the economics table:
// $XDG_CONFIG_HOME/tokenomics/economics.json, defaulting to
// ~/.config/tokenomics/economics.json. The file need not exist; LoadOrDefault
// falls back to the embedded default when it is absent.
func UserConfigPath() string {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return ""
		}
		base = home + string(os.PathSeparator) + ".config"
	}
	return base + string(os.PathSeparator) + "tokenomics" + string(os.PathSeparator) + "economics.json"
}

// Load reads and parses an economics table from a file on disk. It streams the
// file through the byte-capped ParseReader, so an oversized config file is never
// slurped whole into memory (RES-14).
func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: load %s: %w", path, err)
	}
	defer f.Close()
	c, err := ParseReader(f)
	if err != nil {
		return Config{}, err
	}
	return c, nil
}

// LoadOrDefault returns the table from path if the file exists, otherwise the
// embedded default. source describes which was used (the path, or "embedded
// default").
func LoadOrDefault(path string) (cfg Config, source string, err error) {
	if path != "" {
		if _, statErr := os.Stat(path); statErr == nil {
			c, loadErr := Load(path)
			if loadErr != nil {
				return Config{}, path, loadErr
			}
			return c, path, nil
		}
	}
	c, defErr := Default()
	return c, "embedded default", defErr
}

// Model looks up a model by name. An exact row always wins; failing that, a
// dated release ID ("claude-haiku-4-5-20251001") falls back to its undated
// family row ("claude-haiku-4-5"), so the catalog needs only one row per
// family and harness logs that record dated IDs still price correctly.
func (c Config) Model(name string) (Model, bool) {
	for _, m := range c.Models {
		if m.Name == name {
			return m, true
		}
	}
	if alias, ok := stripDatedSuffix(name); ok {
		for _, m := range c.Models {
			if m.Name == alias {
				return m, true
			}
		}
	}
	return Model{}, false
}

// stripDatedSuffix reduces a dated model release ID to its family alias:
// "claude-haiku-4-5-20251001" → "claude-haiku-4-5". It requires a trailing
// hyphen followed by exactly 8 digits, so versioned family names like
// "claude-sonnet-4-6" are never truncated.
func stripDatedSuffix(name string) (string, bool) {
	i := strings.LastIndex(name, "-")
	if i <= 0 || len(name)-i-1 != 8 {
		return "", false
	}
	for _, r := range name[i+1:] {
		if r < '0' || r > '9' {
			return "", false
		}
	}
	return name[:i], true
}

// PriceAt returns the price for model at time t (date-aware).
func (c Config) PriceAt(model string, t time.Time) (ModelPrice, bool) {
	m, ok := c.Model(model)
	if !ok {
		return ModelPrice{}, false
	}
	return m.PriceAt(t)
}

// CostUSD computes the USD cost of usage for model at time t, reading prices
// from the table (date-aware) and applying the requested global modifiers.
// It returns an error when the model or a price for t is unknown.
//
// For a CreditPriced model the per-MTok figures are credits; the credit cost is
// scaled to USD via CreditsPerUSD (default 100 credits = $1). USD-priced models
// return the figure unchanged. Modifiers apply after unit conversion so a
// −50% batch discount halves the final USD either way.
func (c Config) CostUSD(model string, t time.Time, u Usage, opt CostOptions) (float64, error) {
	m, ok := c.Model(model)
	if !ok {
		return 0, fmt.Errorf("config: no price for model %q at %s", model, t.Format(time.RFC3339))
	}
	p, ok := m.PriceAt(t)
	if !ok {
		return 0, fmt.Errorf("config: no price for model %q at %s", model, t.Format(time.RFC3339))
	}
	const perMTok = 1.0 / 1_000_000.0
	cost := float64(u.InputTokens)*perMTok*p.InputPerMTok +
		float64(u.OutputTokens)*perMTok*p.OutputPerMTok +
		float64(u.CacheReadTokens)*perMTok*p.CacheReadPerMTok +
		float64(u.CacheWrite5mTokens)*perMTok*p.CacheWrite5mPerMTok +
		float64(u.CacheWrite1hTokens)*perMTok*p.CacheWrite1hPerMTok

	if m.CreditPriced {
		cost = c.CreditsToUSD(cost) // credits → USD (VAL-COST-002)
	}

	mod := 1.0
	if opt.FastMode && c.Modifiers.FastMode > 0 {
		mod *= c.Modifiers.FastMode
	}
	if opt.Batch && c.Modifiers.Batch > 0 {
		mod *= c.Modifiers.Batch
	}
	if opt.DataResidencyUS && c.Modifiers.DataResidencyUS > 0 {
		mod *= c.Modifiers.DataResidencyUS
	}
	return cost * mod, nil
}

// CreditsToUSD converts provider credits (e.g. Codex, 100 credits = $1) to USD
// using the configured rate. Returns 0 if the rate is unset.
func (c Config) CreditsToUSD(credits float64) float64 {
	if c.CreditsPerUSD <= 0 {
		return 0
	}
	return credits / c.CreditsPerUSD
}
