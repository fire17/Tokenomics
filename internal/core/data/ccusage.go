package data

import (
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"time"

	"tokenomics/internal/core/registry"
)

// CcusageProvider is the OPTIONAL external DataProvider. When ccusage is
// available it runs `ccusage <granularity> --json` (Claude) and
// `ccusage codex <granularity> --json` (Codex) and maps the output into the
// normalized model. When ccusage is absent it reports Available()==false and
// Usage() is a graceful no-op, so the native provider still works.
//
// Command, Runner, and Probe are injectable so the mapping and the
// absent-fallback path are proven deterministically without the real binary.
// The default Command uses npx per AGENTS.md, so a direct install is not
// required for the live path.
type CcusageProvider struct {
	// Command is the base argv used to invoke ccusage, e.g. {"ccusage"} or
	// {"npx", "--yes", "ccusage@latest"}. Empty → DefaultCcusageCommand.
	Command []string
	// Granularity is the ccusage window subcommand (daily|monthly|session).
	// Empty → "daily" (per-day, per-model breakdown).
	Granularity string
	// Runner runs the base command with the given extra args and returns stdout.
	// Nil → exec the Command.
	Runner func(ctx context.Context, args ...string) ([]byte, error)
	// Probe reports whether ccusage can be invoked. Nil → look up a direct
	// ccusage binary on PATH (so DefaultData stays a graceful no-op when the
	// binary is not installed).
	Probe func(ctx context.Context) bool
}

// DefaultCcusageCommand is the AGENTS.md-sanctioned invocation form.
func DefaultCcusageCommand() []string { return []string{"npx", "--yes", "ccusage@latest"} }

// NewCcusageProvider returns a provider whose default availability check looks
// for a directly-installed `ccusage` binary; when absent it is a no-op and the
// native provider serves data. Use NewNpxCcusageProvider to exercise the live
// npx path.
func NewCcusageProvider() *CcusageProvider { return &CcusageProvider{} }

// NewNpxCcusageProvider returns a provider that invokes ccusage via npx (per
// AGENTS.md) and reports available when npx is on PATH — the live path when no
// direct ccusage binary is installed but the network is available.
func NewNpxCcusageProvider() *CcusageProvider {
	return &CcusageProvider{
		Command: DefaultCcusageCommand(),
		Probe: func(ctx context.Context) bool {
			_, err := exec.LookPath("npx")
			return err == nil
		},
	}
}

// compile-time proof the ccusage provider satisfies the seam.
var _ registry.DataProvider = (*CcusageProvider)(nil)

// ID returns the provider's stable registry identifier ("ccusage").
func (p *CcusageProvider) ID() string { return "ccusage" }

// DisplayName returns the human-readable provider label.
func (p *CcusageProvider) DisplayName() string { return "ccusage (optional external provider)" }

func (p *CcusageProvider) command() []string {
	if len(p.Command) == 0 {
		return []string{"ccusage"}
	}
	return p.Command
}

func (p *CcusageProvider) granularity() string {
	if p.Granularity == "" {
		return "daily"
	}
	return p.Granularity
}

// Available reports whether ccusage can be invoked. With no injected Probe it
// looks for a direct `ccusage` binary on PATH (npx-based invocation must be
// opted into explicitly via Command/Probe to avoid a slow default probe).
func (p *CcusageProvider) Available(ctx context.Context) bool {
	if p.Probe != nil {
		return p.Probe(ctx)
	}
	_, err := exec.LookPath(p.command()[0])
	return err == nil
}

// run invokes ccusage with the given args, returning stdout.
func (p *CcusageProvider) run(ctx context.Context, args ...string) ([]byte, error) {
	if p.Runner != nil {
		return p.Runner(ctx, args...)
	}
	base := p.command()
	full := append(append([]string{}, base[1:]...), args...)
	return exec.CommandContext(ctx, base[0], full...).Output()
}

// Usage maps ccusage output into normalized records. When ccusage is
// unavailable it returns an empty result and no error (graceful no-op). A
// failure of one subcommand does not sink the other.
func (p *CcusageProvider) Usage(ctx context.Context, q registry.Query) (registry.UsageResult, error) {
	if !p.Available(ctx) {
		return registry.UsageResult{}, nil
	}
	var recs []registry.UsageRecord
	g := p.granularity()

	if out, err := p.run(ctx, g, "--json"); err == nil {
		if mapped, merr := MapCcusageClaude(out); merr == nil {
			recs = append(recs, mapped...)
		}
	}
	if out, err := p.run(ctx, "codex", g, "--json"); err == nil {
		if mapped, merr := MapCcusageCodex(out); merr == nil {
			recs = append(recs, mapped...)
		}
	}
	return registry.UsageResult{Records: FilterWindow(recs, q)}, nil
}

// ---------------------------------------------------------------------------
// ccusage JSON mapping
// ---------------------------------------------------------------------------

// ccusageClaudeReport is the shape of `ccusage <daily|monthly|session> --json`.
// The window rows live under whichever key matches the granularity; all three
// are decoded and the non-empty one is used.
type ccusageClaudeReport struct {
	Daily   []ccusageClaudeRow `json:"daily"`
	Monthly []ccusageClaudeRow `json:"monthly"`
	Session []ccusageClaudeRow `json:"session"`
}

type ccusageClaudeRow struct {
	Period          string               `json:"period"`
	ModelBreakdowns []ccusageClaudeModel `json:"modelBreakdowns"`
	Metadata        struct {
		LastActivity string `json:"lastActivity"`
	} `json:"metadata"`
}

type ccusageClaudeModel struct {
	ModelName           string `json:"modelName"`
	InputTokens         int64  `json:"inputTokens"`
	OutputTokens        int64  `json:"outputTokens"`
	CacheCreationTokens int64  `json:"cacheCreationTokens"`
	CacheReadTokens     int64  `json:"cacheReadTokens"`
}

// MapCcusageClaude maps a ccusage Claude report into per-period, per-model
// normalized records.
func MapCcusageClaude(data []byte) ([]registry.UsageRecord, error) {
	var rep ccusageClaudeReport
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("ccusage: parse claude report: %w", err)
	}
	rows := rep.Daily
	if len(rows) == 0 {
		rows = rep.Monthly
	}
	if len(rows) == 0 {
		rows = rep.Session
	}
	var out []registry.UsageRecord
	for _, row := range rows {
		ts := parseCcusagePeriod(row.Period, row.Metadata.LastActivity)
		for _, m := range row.ModelBreakdowns {
			rec := registry.UsageRecord{
				Harness:             "claude",
				Model:               m.ModelName,
				Timestamp:           ts,
				InputTokens:         m.InputTokens,
				OutputTokens:        m.OutputTokens,
				CacheReadTokens:     m.CacheReadTokens,
				CacheCreationTokens: m.CacheCreationTokens,
			}
			rec.TotalTokens = rec.InputTokens + rec.OutputTokens + rec.CacheReadTokens + rec.CacheCreationTokens
			out = append(out, rec)
		}
	}
	return out, nil
}

// ccusageCodexReport is the shape of `ccusage codex <granularity> --json`.
type ccusageCodexReport struct {
	Daily   []ccusageCodexRow `json:"daily"`
	Monthly []ccusageCodexRow `json:"monthly"`
	Session []ccusageCodexRow `json:"session"`
}

type ccusageCodexRow struct {
	Date   string                       `json:"date"`
	Period string                       `json:"period"`
	Models map[string]ccusageCodexModel `json:"models"`
}

type ccusageCodexModel struct {
	InputTokens           int64 `json:"inputTokens"`
	OutputTokens          int64 `json:"outputTokens"`
	CacheCreationTokens   int64 `json:"cacheCreationTokens"`
	CacheReadTokens       int64 `json:"cacheReadTokens"`
	ReasoningOutputTokens int64 `json:"reasoningOutputTokens"`
	TotalTokens           int64 `json:"totalTokens"`
}

// MapCcusageCodex maps a ccusage Codex report into per-period, per-model
// normalized records. cacheReadTokens maps to the cached-input category and
// reasoningOutputTokens is a subset of output; TotalTokens is authoritative.
func MapCcusageCodex(data []byte) ([]registry.UsageRecord, error) {
	var rep ccusageCodexReport
	if err := json.Unmarshal(data, &rep); err != nil {
		return nil, fmt.Errorf("ccusage: parse codex report: %w", err)
	}
	rows := rep.Daily
	if len(rows) == 0 {
		rows = rep.Monthly
	}
	if len(rows) == 0 {
		rows = rep.Session
	}
	var out []registry.UsageRecord
	for _, row := range rows {
		period := row.Date
		if period == "" {
			period = row.Period
		}
		ts := parseCcusagePeriod(period, "")
		for name, m := range row.Models {
			total := m.TotalTokens
			if total == 0 {
				total = m.InputTokens + m.OutputTokens
			}
			out = append(out, registry.UsageRecord{
				Harness:             "codex",
				Model:               name,
				Timestamp:           ts,
				InputTokens:         m.InputTokens,
				OutputTokens:        m.OutputTokens,
				CacheReadTokens:     m.CacheReadTokens,
				CacheCreationTokens: m.CacheCreationTokens,
				ReasoningTokens:     m.ReasoningOutputTokens,
				TotalTokens:         total,
			})
		}
	}
	return out, nil
}

// parseCcusagePeriod turns a ccusage period label into a timestamp. It accepts
// a day ("2006-01-02"), a month ("2006-01"), or falls back to an RFC3339
// lastActivity; unknown labels (e.g. a session id) yield the zero time.
func parseCcusagePeriod(period, lastActivity string) time.Time {
	if t, err := time.Parse("2006-01-02", period); err == nil {
		return t
	}
	if t, err := time.Parse("2006-01", period); err == nil {
		return t
	}
	if lastActivity != "" {
		if t, err := time.Parse(time.RFC3339, lastActivity); err == nil {
			return t
		}
	}
	return time.Time{}
}
