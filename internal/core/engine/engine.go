package engine

import (
	"context"
	"os"
	"runtime"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/data"
	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/econ"
	"tokenomics/internal/core/economics"
	"tokenomics/internal/core/providers"
	"tokenomics/internal/core/registry"
	"tokenomics/internal/core/snapshot"
)

// Options configures snapshot assembly.
type Options struct {
	ToolVersion string
	// Now lets callers inject the timestamp (tests/determinism). Zero → time.Now.
	Now time.Time
	// Config is the economics table to use. If empty, the embedded default is loaded.
	Config config.Config
	// DetectSources overrides the detection seams (PATH/exec/filesystem/keychain/
	// account/rollout). Nil → detect.DefaultSources() (the real machine). Tests
	// and deterministic snapshots inject stub sources here.
	DetectSources *detect.Sources
	// DataProviderID selects the usage source ("native" default, "ccusage").
	// Ignored when Provider is set; an unavailable selection falls back to native.
	DataProviderID string
	// Provider injects a DataProvider directly (tests/fixtures). When nil the
	// engine selects from the default registry using DataProviderID.
	Provider registry.DataProvider
	// CatalogPath is the user-editable recommendation catalog source
	// (VAL-MENU-REG-001). Empty → providers.CatalogPath() (the real
	// ~/.config/tokenomics/catalog.json); tests inject a temp file. A missing
	// file yields the embedded defaults; a malformed one degrades to the
	// defaults without failing snapshot assembly.
	CatalogPath string
}

// Assemble builds the snapshot. It never panics on missing data: absent
// harnesses, empty usage, blocked credentials, and unknown auth all degrade to
// friendly zero/unknown states.
func Assemble(ctx context.Context, opts Options) (snapshot.Snapshot, error) {
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	cfg := opts.Config
	if len(cfg.Models) == 0 {
		c, err := config.Default()
		if err != nil {
			return snapshot.Snapshot{}, err
		}
		cfg = c
	}

	srcs := detect.DefaultSources()
	if opts.DetectSources != nil {
		srcs = *opts.DetectSources
	}

	// The harness registry enumerates WHICH harnesses exist (open-closed seam,
	// VAL-ARCH-004); the detect package decides HOW to detect each. Adding a
	// harness provider makes it detected without editing detection logic.
	reg := providers.DefaultHarnesses()
	// The recommendation catalog is a data-driven registry seeded from the
	// embedded defaults and merged with the user-editable source (VAL-MENU-REG-001).
	// A malformed user file degrades to the embedded defaults rather than failing
	// the whole snapshot.
	catPath := opts.CatalogPath
	if catPath == "" {
		catPath = providers.CatalogPath()
	}
	cat, err := providers.LoadCatalog(catPath)
	if err != nil {
		cat = providers.DefaultCatalog()
	}

	specs := make([]detect.HarnessSpec, 0, reg.Len())
	for _, p := range reg.List() {
		specs = append(specs, detect.SpecForID(p.ID(), p.DisplayName()))
	}
	var toolIDs []string
	for _, rec := range cat.List() {
		if rec.Category != "method" { // method entries use rules, not signatures
			toolIDs = append(toolIDs, rec.ID)
		}
	}

	det := detect.Detect(ctx, srcs, detect.Request{HarnessSpecs: specs, ToolIDs: toolIDs})

	// Usage ingestion: parse the machine's Claude/Codex logs (or the selected
	// provider) into normalized records, then roll them into windows and
	// per-harness totals.
	records := ingest(ctx, opts)

	sav := savings(cfg, records, det, now)
	s := snapshot.Snapshot{
		SchemaVersion: snapshot.SchemaVersion,
		GeneratedAt:   now.UTC(),
		System:        systemInfo(opts.ToolVersion),
		Harnesses:     harnesses(reg, det, records, cfg),
		Windows:       windows(cfg, records, now),
		Savings:       sav,
		Detection:     detection(cat, det),
		DailyDrivers:  dailyDrivers(records),
		DailySeries:   dailySeries(cfg, records, now, dailySeriesDays),
		Catalog:       catalog(cat, det),
	}
	s.Rating = rating(cfg, cat, s.Detection.Methods, records, sav.PlanSubsidyMultiplier)
	// Derived bottom-line metrics (NEXT-BEST-ACTION + WASTED-PCT) read the just-
	// assembled catalog (Present flags + multipliers), the measured 30-day spend,
	// and the all-time token total (Total window == all records) — so they are a
	// pure function of the snapshot above, never hardcoded.
	s.NextBestAction, s.WastedPct = derivedBottomLine(s.Catalog, s.Windows.Month.CostUSD, s.Windows.Total.Tokens.TotalTokens)
	return s, nil
}

func systemInfo(toolVersion string) snapshot.SystemInfo {
	host, err := os.Hostname()
	if err != nil || host == "" {
		host = "unknown"
	}
	if toolVersion == "" {
		toolVersion = "dev"
	}
	return snapshot.SystemInfo{
		OS:          runtime.GOOS,
		Arch:        runtime.GOARCH,
		Hostname:    host,
		ToolVersion: toolVersion,
		GoVersion:   runtime.Version(),
	}
}

// harnesses projects the detected harnesses (present, version, resolved path,
// plan, auth mode) onto the snapshot, enumerated in registry order. Plan and
// auth are attached when known regardless of presence (Codex plan is readable
// from rollout data even if the binary is not on PATH).
func harnesses(reg *registry.HarnessRegistry, det detect.Result, records []registry.UsageRecord, cfg config.Config) []snapshot.HarnessUsage {
	byHarness := map[string][]registry.UsageRecord{}
	for _, r := range records {
		byHarness[r.Harness] = append(byHarness[r.Harness], r)
	}
	out := make([]snapshot.HarnessUsage, 0, reg.Len())
	for _, p := range reg.List() {
		id := p.ID()
		hr := det.HarnessByID(id)
		plan := det.PlanFor(id)
		auth := det.AuthFor(id)
		usage := byHarness[id]
		h := snapshot.HarnessUsage{
			Name:    id,
			Present: hr.Present,
			Version: hr.Version,
			Path:    hr.Path,
			Models:  usageModels(cfg, usage),
			Totals:  harnessTotals(usage),
			CostUSD: economics.CostOfRecords(cfg, usage, config.CostOptions{}).TotalUSD,
		}
		if plan.Tier != detect.PlanUnknown {
			h.Plan = plan.Tier
		}
		if auth.Mode != detect.AuthUnknown {
			h.AuthMode = auth.Mode
		}
		out = append(out, h)
	}
	return out
}

// dailyDrivers projects the core-ranked "daily driver" models and effort levels
// (VAL-RANK-CORE-001) onto the snapshot so the first-run questionnaire can
// present them in the order actually found (VAL-QA-RANK-001). Ranking order and
// tiebreaks are owned by economics.Rank* — this only projects the result.
func dailyDrivers(records []registry.UsageRecord) snapshot.DailyDrivers {
	agg := data.Summarize(records)
	project := func(r []economics.Ranked) []snapshot.RankedDriver {
		if len(r) == 0 {
			return nil
		}
		out := make([]snapshot.RankedDriver, 0, len(r))
		for _, e := range r {
			out = append(out, snapshot.RankedDriver{Key: e.Key, TotalTokens: e.TotalTokens, Rank: e.Rank})
		}
		return out
	}
	return snapshot.DailyDrivers{
		Models:  project(economics.RankModels(agg)),
		Efforts: project(economics.RankEfforts(agg)),
	}
}

// detection surfaces the auth/plan summary (Claude as the primary harness) and
// the method-item presence results. Presence is detection-driven; a method the
// rules could not confirm stays false with an "unknown"/"na" confidence — never
// falsely green.
func detection(cat *registry.CatalogRegistry, det detect.Result) snapshot.Detection {
	labels := map[string]string{}
	for _, rec := range cat.List() {
		labels[rec.ID] = rec.Title
	}
	methods := make([]snapshot.MethodStatus, 0, len(det.Methods))
	for _, m := range det.Methods {
		label := labels[m.ID]
		if label == "" {
			label = m.ID
		}
		methods = append(methods, snapshot.MethodStatus{
			ID:         m.ID,
			Label:      label,
			Present:    m.Present,
			Confidence: m.Confidence,
			Note:       m.Note,
		})
	}
	claudeAuth := det.AuthFor("claude")
	claudePlan := det.PlanFor("claude")
	return snapshot.Detection{
		AuthMode:       claudeAuth.Mode,
		PlanConfidence: claudePlan.Confidence,
		Methods:        methods,
	}
}

// catalog projects the recommendation catalog into the snapshot with each
// entry's detection-driven Present flag: method entries from the method rules,
// all other entries from their distribution-signature detection. The static
// Confidence field keeps its meaning (how grounded the multiplier estimate is),
// while Present drives green rendering.
func catalog(cat *registry.CatalogRegistry, det detect.Result) []snapshot.CatalogEntry {
	tools := map[string]detect.ToolResult{}
	for _, t := range det.Tools {
		tools[t.ID] = t
	}
	methods := map[string]detect.MethodResult{}
	for _, m := range det.Methods {
		methods[m.ID] = m
	}

	list := cat.List()
	out := make([]snapshot.CatalogEntry, 0, len(list))
	for _, rec := range list {
		// Three-valued detection: a rec whose probe never RAN is not "absent", it is
		// UNKNOWN. probed is false exactly when no rule/signature covered this rec —
		// today the placeholder method rec `0shot-distilation` (detect.Methods only
		// evaluates the three real method rules). We never invent a probe to paper
		// over the gap; we state it (detect.UnprobeableReason).
		present, probed := false, false
		if rec.Category == "method" {
			m, ok := methods[rec.ID]
			present, probed = m.Present, ok
		} else {
			t, ok := tools[rec.ID]
			present, probed = t.Present, ok
		}
		var unprobedReason string
		if !probed {
			var ok bool
			if unprobedReason, ok = detect.UnprobeableReason(rec.ID); !ok {
				unprobedReason = detect.GenericUnprobedReason
			}
		}
		entry := snapshot.CatalogEntry{
			ID:                  rec.ID,
			Title:               rec.Title,
			Category:            rec.Category,
			Present:             present,
			Unprobeable:         !probed,
			UnprobedReason:      unprobedReason,
			Confidence:          rec.Confidence,
			EffectiveMultiplier: rec.EffectiveMultiplier,
			Formula:             rec.Formula,
			Rationale:           rec.Rationale,
			TokenMultiplier:     rec.TokenMultiplier,
			CostMultiplier:      rec.CostMultiplier,
			ActionOptions:       rec.ActionOptions,
			Blurb:               rec.Blurb,
			Placeholder:         rec.Placeholder,
			Scope:               rec.Scope,
			IncompatibleWith:    rec.IncompatibleWith,
			// Authored-recommendation fields flow through automatically.
			URL:           rec.URL,
			UseCase:       rec.UseCase,
			MultiplierMin: rec.MultiplierMin,
			MultiplierMax: rec.MultiplierMax,
			Setup:         projectSetup(rec.Setup),
			Source:        rec.Source,
		}
		// Populate the savings % from the ONE derivation (snapshot.SavingsPercent),
		// so headless JSON consumers read savings_percent without re-deriving it.
		entry.SavingsPct = entry.SavingsPercent()
		// Additive snapshot-v2: attach the sectioned econ decomposition for a
		// built-in rec so the what-if frontend reads real per-section r-bands
		// (authored/user recs have none → fields stay empty/omitempty).
		projectSectioned(&entry, rec.ID)
		out = append(out, entry)
	}
	return out
}

// projectSetup maps a registry rec's per-harness Setup into the snapshot's
// mirror type (snapshot is a leaf package and does not import registry). A nil
// map projects to nil so omitempty keeps the JSON clean for non-authored recs.
func projectSetup(in map[string]registry.HarnessSetup) map[string]snapshot.HarnessSetup {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]snapshot.HarnessSetup, len(in))
	for id, hs := range in {
		out[id] = snapshot.HarnessSetup{
			Install:  hs.Install,
			Prep:     hs.Prep,
			Activate: hs.Activate,
			Skills:   hs.Skills,
		}
	}
	return out
}

// projectSectioned attaches the sectioned econ decomposition (Plane, Provenance,
// per-section r-bands, optional Quality band) onto a snapshot entry when id names
// a built-in rec. It is the additive snapshot-v2 seam: the authoritative model in
// internal/core/econ mirrored into the leaf snapshot Band type. Unknown ids (an
// authored/user rec with no decomposition) are left untouched, so the fields stay
// empty and omitempty keeps the JSON clean.
func projectSectioned(entry *snapshot.CatalogEntry, id string) {
	m, ok := econ.LookupMethod(id)
	if !ok {
		return
	}
	entry.Plane = string(m.Plane)
	entry.Provenance = string(m.Provenance)
	if len(m.BySection) > 0 {
		entry.Sections = make(map[string]snapshot.Band, len(m.BySection))
		for sec, b := range m.BySection {
			entry.Sections[sec] = snapshot.Band(b)
		}
	}
	if m.Quality != nil {
		q := snapshot.Band(*m.Quality)
		entry.Quality = &q
	}
}
