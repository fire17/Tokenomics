package econ

import "sync"

// This is the STRUCTURED sectioned decomposition of the 20 built-in
// recommendations — the migration of catalog.go's prose "share × reduction"
// Formula strings into per-section r-bands + optional quality band + provenance.
// It mirrors web/src/econ/mock.ts one-to-one (same ids, sections, bands,
// provenance) so client and server agree; econ_diff_test.go pins the equivalence.
//
// It deliberately lives HERE, not on registry.Recommendation / in the snapshot:
// keeping the sectioned data out of the frozen snapshot contract means
// SchemaVersion "1" is untouched and goldens stay byte-clean. The point-multiplier
// the snapshot renders (registry.EffectiveMultiplier) and this sectioned
// decomposition are two views of the same rec; PreviewEffective bridges them.
//
// HONESTY: every seed is provenance ProvAssumed | ProvVendorClaimed — never
// ProvMeasured (INV-calc confirmed all 20 catalog seeds are ESTIMATES). The
// grounding doc line for each is in the trailing comment (docs/multiplier-
// reresearch.md, docs/multiplier-rationale.md, catalog.go).

// SECTION_IDS — stable section keys shared with the client mock + timeseries.
const (
	SectionGrepFind  = "grepfind"
	SectionFileReads = "filereads"
	SectionCodeGen   = "codegen"
	SectionReasoning = "reasoning"
	SectionToolCalls = "toolcalls"
	SectionOverhead  = "overhead"
)

// DefaultSections is the defensible population-average Platonic Context Bar.
// Weights are DOLLAR-share of a coding-heavy agentic session (cache-read 0.1×,
// input 1.25×, output 5× — output-priced tokens dominate dollars). They sum to 1.
// Each is a population default; per-user background analysis or a manual drag
// re-weights them (see SectionsFromMix). Grounding cites are in mock.ts.
func DefaultSections() []Section {
	return []Section{
		{ID: SectionGrepFind, Label: "Tool search (grep / find / locate)", Weight: 0.18},
		{ID: SectionFileReads, Label: "File reads (read-to-edit + orient)", Weight: 0.17},
		{ID: SectionCodeGen, Label: "Code-gen / output", Weight: 0.22},
		{ID: SectionReasoning, Label: "Reasoning / thinking", Weight: 0.13},
		{ID: SectionToolCalls, Label: "MCP / tool-call output + logs", Weight: 0.20},
		{ID: SectionOverhead, Label: "System prompt / overhead", Weight: 0.10},
	}
}

// wholeBar applies one band to every default section (a uniform whole-bar lever,
// e.g. a price change).
func wholeBar(b Band) map[string]Band {
	return map[string]Band{
		SectionGrepFind: b, SectionFileReads: b, SectionCodeGen: b,
		SectionReasoning: b, SectionToolCalls: b, SectionOverhead: b,
	}
}

func qualityPtr(b Band) *Band { return &b }

// CatalogMethods is the 20 built-in recommendations mapped to the sectioned
// schema. Order mirrors catalog.go / mock.ts.
func CatalogMethods() []Method {
	return []Method{
		{
			ID: "0shot-distilation", Label: "Auto-0Shot-Distilation (mock)",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: map[string]Band{
				SectionReasoning: BandFromMult(1.3, 1.6, 2.0),
				SectionCodeGen:   BandFromMult(1.2, 1.4, 1.8),
			},
		}, // catalog.go:85 (mock placeholder). ~whole-bar realistic ×1.13; catalog ×2.0 is a placeholder, not a slice figure.
		{
			ID: "plan-arbitrage", Label: "Plan arbitrage (subsidized Max plan)",
			Plane: PlanePrice, Provenance: ProvAssumed,
			BySection: wholeBar(BandFromMult(8, 25, 40)),
		}, // catalog.go:98. whole-bar realistic ×25, optimistic ×40 (catalog anchor). Catalog's own Rationale forbids treating ×40 as a fixed claim.
		{
			ID: "codex-utilization", Label: "Codex utilization (efficient workhorse)",
			Plane: PlanePrice, Provenance: ProvAssumed,
			BySection: map[string]Band{
				SectionReasoning: BandFromMult(1.8, 3.0, 3.36),
				SectionCodeGen:   BandFromMult(1.5, 2.5, 3.36),
			},
			Quality: qualityPtr(QualityBand(1.15, 1.4, 2.0)),
		}, // catalog.go:111 (×3.36 per-work) + rationale.md:101 (slice-diluted ×1.3). E≈1.79. ×3.36 is per-work, not whole-session.
		{
			ID: "auto-compaction", Label: "Auto-compaction / context hygiene",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: map[string]Band{
				SectionFileReads: BandFromPct(0.35, 0.50, 0.65),
				SectionToolCalls: BandFromPct(0.35, 0.50, 0.65),
				SectionReasoning: BandFromPct(0.20, 0.35, 0.50),
				SectionOverhead:  BandFromPct(0.10, 0.20, 0.30),
			},
		}, // catalog.go:124. ~whole-bar realistic ×1.33. Catalog ×3.67 is turn-accumulation, not a bar-slice cut — the static snapshot honestly shows less.
		{
			ID: "nexus", Label: "Nexus (async session control plane)",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: map[string]Band{
				SectionFileReads: BandFromPct(0.03, 0.06, 0.12),
				SectionToolCalls: BandFromPct(0.03, 0.06, 0.12),
				SectionReasoning: BandFromPct(0.02, 0.05, 0.10),
			},
		}, // catalog.go:137. ~whole-bar realistic ×1.03 (catalog ×1.10, mostly enabler value not direct token cut).
		{
			ID: "choreo", Label: "Choreo (live swarm viewer)",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: map[string]Band{SectionCodeGen: BandFromPct(0.005, 0.015, 0.04)},
		}, // catalog.go:150. ~whole-bar realistic ×1.003 (catalog ×1.02, negligible/indirect).
		{
			ID: "cship", Label: "cship statusline (live cost visibility)",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: wholeBar(BandFromPct(0.04, 0.09, 0.15)),
		}, // catalog.go:163. ~whole-bar realistic ×1.10 (matches catalog ×1.10).
		{
			ID: "ponytail", Label: "ponytail (leaner code output)",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: map[string]Band{SectionCodeGen: BandFromPct(0.40, 0.50, 0.70)},
		}, // reresearch.md:20 + catalog.go:176. ~whole-bar realistic ×1.12 (matches catalog ×1.12).
		{
			ID: "caveman", Label: "caveman (compresses output prose)",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: map[string]Band{SectionCodeGen: BandFromPct(0.10, 0.135, 0.20)},
		}, // reresearch.md:51 + catalog.go:189. ~whole-bar realistic ×1.03 (matches catalog ×1.04).
		{
			ID: "semble", Label: "Semble (semantic code search)",
			Plane: PlaneConsumption, Provenance: ProvVendorClaimed,
			BySection: map[string]Band{
				SectionGrepFind:  BandFromPct(0.60, 0.80, 0.90),
				SectionFileReads: BandFromPct(0.30, 0.60, 0.80),
			},
		}, // reresearch.md:92 + catalog.go:202. ~whole-bar realistic ×1.33 (catalog ×1.37).
		{
			ID: "headroom", Label: "headroom (reversible context compression)",
			Plane: PlaneConsumption, Provenance: ProvVendorClaimed,
			BySection: map[string]Band{
				SectionToolCalls: BandFromPct(0.35, 0.50, 0.79),
				SectionFileReads: BandFromPct(0.15, 0.25, 0.50),
			},
		}, // rationale.md:77 (catalog ×1.16) + reresearch.md:123 (recommended ×1.45 → optimistic). ~whole-bar realistic ×1.17.
		{
			ID: "codebase-memory-mcp", Label: "codebase-memory-mcp (cached code map)",
			Plane: PlaneConsumption, Provenance: ProvVendorClaimed,
			BySection: map[string]Band{
				SectionGrepFind:  BandFromPct(0.20, 0.30, 0.50),
				SectionFileReads: BandFromPct(0.10, 0.15, 0.30),
			},
		}, // reresearch.md:157 + catalog.go:228. ~whole-bar realistic ×1.09 (catalog ×1.10).
		{
			ID: "deepwiki-rs", Label: "deepwiki-rs (precomputed repo wiki)",
			Plane: PlaneConsumption, Provenance: ProvVendorClaimed,
			BySection: map[string]Band{
				SectionGrepFind:  BandFromPct(0.10, 0.15, 0.30),
				SectionFileReads: BandFromPct(0.05, 0.10, 0.20),
			},
		}, // reresearch.md:181 + catalog.go:241. ~whole-bar realistic ×1.05 (catalog ×1.04).
		{
			ID: "progress-report", Label: "Progress-report (session dossier)",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: map[string]Band{
				SectionReasoning: BandFromPct(0.01, 0.03, 0.06),
				SectionOverhead:  BandFromPct(0.01, 0.03, 0.06),
			},
		}, // catalog.go:254. ~whole-bar realistic ×1.007 (catalog ×1.03, negligible/indirect).
		{
			ID: "agent-reach", Label: "Agent-Reach (high-quality web search)",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: map[string]Band{SectionToolCalls: BandFromPct(0.05, 0.12, 0.25)},
		}, // catalog.go:267. ~whole-bar realistic ×1.02 (catalog ×1.03).
		{
			ID: "no-mistakes-pipeline", Label: "no-mistakes pipeline (quality gate)",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: map[string]Band{
				SectionCodeGen:  BandFromPct(0.02, 0.05, 0.10),
				SectionOverhead: BandFromMult(0.97, 0.98, 1.0),
			},
		}, // catalog.go:280. ~whole-bar realistic ×1.01 (catalog ×1.02; gate overhead nets most of the rework saving away).
		{
			ID: "babysitter", Label: "Babysitter (turn-by-turn monitor)",
			Plane: PlaneConsumption, Provenance: ProvAssumed,
			BySection: map[string]Band{
				SectionCodeGen:   BandFromPct(0.05, 0.10, 0.18),
				SectionReasoning: BandFromPct(0.03, 0.06, 0.12),
			},
			Quality: qualityPtr(QualityBand(1.01, 1.03, 1.08)),
		}, // catalog.go:293. ~whole-bar realistic ×1.05 consumption × q1.03 (catalog ×1.08; overhead offsets some).
		{
			ID: "zenith", Label: "Zenith harness (verified completion)",
			Plane: PlaneQuality, Provenance: ProvAssumed,
			BySection: map[string]Band{
				SectionReasoning: BandFromMult(0.95, 0.90, 0.85), // r>1: spends 5–18% MORE on orchestration
				SectionToolCalls: BandFromMult(0.95, 0.90, 0.85),
			},
			Quality: qualityPtr(QualityBand(1.05, 1.15, 1.30)),
		}, // catalog.go:306. Spends more (R≈1.04) but q≈1.15 → E ≈ ×1.11. Token-negative, quality-positive.
		{
			ID: "model-auto-select", Label: "Model auto-select (per-task model)",
			Plane: PlanePrice, Provenance: ProvAssumed,
			BySection: map[string]Band{
				SectionReasoning: BandFromMult(1.15, 1.6, 2.2),
				SectionCodeGen:   BandFromMult(1.15, 1.6, 2.2),
			},
		}, // rationale.md:100 + catalog.go:325. ~whole-bar realistic ×1.15 (catalog ×1.3, range ×1.1–×1.7). Overlap: see overlapPairs.
		{
			ID: "claude-codex-deferral", Label: "Claude→Codex deferral (cheaper workers)",
			Plane: PlanePrice, Provenance: ProvAssumed,
			BySection: map[string]Band{
				SectionReasoning: BandFromMult(1.4, 2.5, 3.36),
				SectionCodeGen:   BandFromMult(1.4, 2.5, 3.36),
			},
		}, // rationale.md:101 + catalog.go:338. ~whole-bar realistic ×1.27 (catalog ×1.3). Overlap: see overlapPairs.
	}
}

// OverlapPairs are non-compounding routing overlaps (mirrors catalog.go
// IncompatibleWith): the UI badges these so a user does not naively multiply them.
// Data, so it stays editable without a code change.
func OverlapPairs() [][2]string {
	return [][2]string{
		{"claude-codex-deferral", "codex-utilization"},
		{"claude-codex-deferral", "model-auto-select"},
		{"model-auto-select", "codex-utilization"},
	}
}

// methodIndex is the memoized id→Method index over CatalogMethods(). The catalog
// literal allocates maps/bands on every construction, and LookupMethod sits on the
// per-entry Assemble path — rebuilding the whole catalog per lookup regressed the
// engine_assemble budget (observed +160ms). Built once; the catalog is immutable.
var (
	methodIndexOnce sync.Once
	methodIndex     map[string]Method
)

// LookupMethod returns the catalog Method for id and whether it is a real built-in
// (false ⇒ no sectioned decomposition exists, e.g. an authored/user rec). Callers
// that must NOT invent an identity band for unknown recs use this instead of
// MethodByID.
func LookupMethod(id string) (Method, bool) {
	methodIndexOnce.Do(func() {
		ms := CatalogMethods()
		methodIndex = make(map[string]Method, len(ms))
		for _, m := range ms {
			methodIndex[m.ID] = m
		}
	})
	m, ok := methodIndex[id]
	return m, ok
}

// MethodByID looks up a catalog Method by id, returning an identity method (no
// effect, never nil) when unknown — so a caller never has to nil-check.
func MethodByID(id string) Method {
	if m, ok := LookupMethod(id); ok {
		return m
	}
	return Method{
		ID: id, Label: id, Plane: PlaneConsumption, Provenance: ProvAssumed,
		BySection: map[string]Band{"all": IdentityBand()},
	}
}

// PreviewEffective is the realistic whole-bar effective-efficiency of one method
// over the default bar — the rec's headline preview number. It BRIDGES the
// sectioned decomposition back to a single multiplier a menu row can show.
func PreviewEffective(id string) float64 {
	return Evaluate(DefaultSections(), []Method{MethodByID(id)}, ClaimRealistic).EffectiveEfficiency
}

// SectionsFromMix resolves the per-user activity-mix into a weighted Section bar —
// the three-tier weight source: population default (DefaultSections) when mix is
// empty; else the default sections re-weighted from mix and normalized to sum to 1
// (so a manual/partial mix is always a valid bar). Keys in mix are section ids;
// unknown keys are ignored, missing sections keep their default weight.
//
// ponytail: mix is supplied today by the profile field (manual) or the population
// default; the background-analysis writer that derives it from real usage traces
// is a later hook that just writes the same map[string]float64 — no signature
// change here.
func SectionsFromMix(mix map[string]float64) []Section {
	base := DefaultSections()
	if len(mix) == 0 {
		return base
	}
	for i := range base {
		if w, ok := mix[base[i].ID]; ok {
			base[i].Weight = w
		}
	}
	return NormalizeWeights(base)
}
