package server

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"

	"tokenomics/internal/core/engine"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/providers"
	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/store"
)

// PreviewSchemaVersion versions the /preview payload shape so the SPA can
// version-gate it (P20). It rides the same v1 contract as the fleet delta.
const PreviewSchemaVersion = "1"

// noSpendCaveat is the single server-authored caveat the SPA shows verbatim when
// the fleet carries no consented spend data, so the affected economic figures
// render "—" instead of a misleading zero (P13, VAL-CONFIG-015). It is the
// server-side localization seam (SEAM-I18N-SERVER); English-only v1.
const noSpendCaveat = "No consented spend data in the fleet yet — impact figures are a projection, not a measured value."

// previewResponse is the POST /v1/configs/{id}/preview payload: the structured
// server-authored PolicyDiff (VAL-CONFIG-010), the shared-core FleetDeltaResult
// (per-dev ratios + aggregate + VERBATIM formula, VAL-CONFIG-012/013/016), the
// affected-dev count (VAL-CONFIG-014), and the spend/caveat flags (VAL-CONFIG-015).
// The SPA renders every field verbatim and re-derives nothing (P0/P12).
type previewResponse struct {
	SchemaVersion string                  `json:"schema_version"`
	Diff          policy.PolicyDiff       `json:"diff"`
	FleetDelta    engine.FleetDeltaResult `json:"fleet_delta"`
	Affected      int                     `json:"affected"`
	HasSpend      bool                    `json:"has_spend"`
	Caveat        string                  `json:"caveat,omitempty"`
}

// previewReq is the preview body: the edited candidate policy the admin is
// authoring in the config editor.
type previewReq struct {
	Policy json.RawMessage `json:"policy"`
}

// handlePreviewConfig answers POST /v1/configs/{id}/preview: it computes, SERVER
// side, the diff of the edited candidate policy against the current baseline and
// the fleet-wide economic delta of deploying it, so the SPA renders spine deltas
// and re-derives nothing (SEAM-I18N-SERVER; VAL-CONFIG-009..016). Requires
// CapConfigWrite.
//
// The baseline is the stored rev named by {id} when it exists, else the current
// org-default policy, else an empty policy — i.e. "what the fleet runs today" vs
// "this edit". The fleet delta reuses engine.FleetDelta over every active device:
// each device's CURRENT active set is the baseline policy's required recs, its
// DESIRED active set is the edited policy's required recs, and its weight is its
// consented 30-day token volume. Devices with no consented spend contribute the
// neutral weight 0 (never a fabricated figure); when the whole fleet has none the
// response flags has_spend=false and ships the caveat.
func (s *Server) handlePreviewConfig(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapConfigWrite); !ok {
		return
	}
	var body previewReq
	if err := decodeJSON(r, &body); err != nil {
		writeBodyError(w, r, err)
		return
	}
	if len(body.Policy) == 0 {
		writeError(w, r, http.StatusBadRequest, "policy is required")
		return
	}
	desired, err := policy.Parse(body.Policy)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid policy: "+err.Error())
		return
	}

	base := s.baselinePolicy(r, r.PathValue("id"))

	// Structured server-authored diff (grouped by rec/section) — never a text diff.
	diff := policy.Diff(base, desired)

	// Fleet-wide economic delta via the shared-core engine (re-derives nothing).
	cat := previewCatalog()
	baseActive := requiredSet(base, cat)
	desiredActive := requiredSet(desired, cat)

	devs, err := s.store.Devs(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "fleet read failed")
		return
	}
	var inputs []engine.DevInput
	hasSpend := false
	for _, d := range devs {
		if d.Status != "active" {
			continue
		}
		tokens := s.devTokens(r, d.DevID)
		if tokens > 0 {
			hasSpend = true
		}
		inputs = append(inputs, engine.DevInput{
			Catalog:        cat,
			CurrentActive:  baseActive,
			DesiredActive:  desiredActive,
			TotalTokens30d: tokens,
		})
	}
	fd := engine.FleetDelta(inputs)

	affected := 0
	for _, dd := range fd.PerDev {
		if dd.Ratio != 1.0 {
			affected++
		}
	}

	resp := previewResponse{
		SchemaVersion: PreviewSchemaVersion,
		Diff:          diff,
		FleetDelta:    fd,
		Affected:      affected,
		HasSpend:      hasSpend,
	}
	if !hasSpend {
		resp.Caveat = noSpendCaveat
	}
	writeJSON(w, r, http.StatusOK, resp)
}

// baselinePolicy resolves the diff/delta baseline for a preview: the stored rev
// {id}'s policy when it names a real rev, else the current org-default policy,
// else an empty policy. A parse failure or a missing baseline degrades to the
// empty policy (all-added diff) rather than erroring — the preview is about the
// EDIT, and an unknown/new draft id is a normal case.
func (s *Server) baselinePolicy(r *http.Request, id string) policy.Policy {
	ctx := r.Context()
	if id != "" && id != "new" && id != "draft" {
		if cfg, revID, ok := s.findRev(ctx, id); ok {
			for _, rv := range cfg.Revs {
				if rv.Rev == revID && len(rv.PolicyJSON) > 0 {
					if p, err := policy.Parse(rv.PolicyJSON); err == nil {
						return p
					}
				}
			}
		}
	}
	if cid, rev, ok, _ := s.store.OrgDefault(ctx); ok {
		if cfg, err := s.store.Config(ctx, cid); err == nil {
			for _, rv := range cfg.Revs {
				if rv.Rev == rev && len(rv.PolicyJSON) > 0 {
					if p, err := policy.Parse(rv.PolicyJSON); err == nil {
						return p
					}
				}
			}
		}
	}
	return policy.Policy{}
}

// findRev locates the config owning the content-addressed rev id and returns it.
func (s *Server) findRev(ctx context.Context, id string) (store.Config, string, bool) {
	cfgs, err := s.store.Configs(ctx)
	if err != nil {
		return store.Config{}, "", false
	}
	for _, c := range cfgs {
		for _, rv := range c.Revs {
			if rv.Rev == id {
				return c, id, true
			}
		}
	}
	return store.Config{}, "", false
}

// devTokens returns a device's consented 30-day token volume — the fleet-delta
// weight. It sums the usage-consented token fields on the device's latest report,
// and only under a live economics/usage consent, so a weight is never fabricated
// (P13/P18). Zero means "no spend data" (contributes the neutral weight 0).
func (s *Server) devTokens(r *http.Request, devID string) int64 {
	ctx := r.Context()
	rep, err := s.store.LatestReport(ctx, devID)
	if err != nil {
		return 0
	}
	var tokens int64
	for _, u := range rep.Usage {
		tokens += u.InputTokens + u.OutputTokens + u.CacheReadTokens +
			u.CacheWrite5mTokens + u.CacheWrite1hTokens
	}
	return tokens
}

// previewCatalog returns the default recommendation catalog projected into
// snapshot entries (multipliers + pairwise incompatibilities) — the SAME catalog
// data the score engine uses, so the preview's effective-multiplier math is
// identical to every other surface (P12). Entries carry no detection state here
// (Present is irrelevant to EffectiveMultiplier over an explicit active set).
func previewCatalog() []snapshot.CatalogEntry {
	recs := providers.DefaultCatalog().List()
	out := make([]snapshot.CatalogEntry, 0, len(recs))
	for _, rec := range recs {
		entry := snapshot.CatalogEntry{
			ID:                  rec.ID,
			Title:               rec.Title,
			Category:            rec.Category,
			EffectiveMultiplier: rec.EffectiveMultiplier,
			TokenMultiplier:     rec.TokenMultiplier,
			CostMultiplier:      rec.CostMultiplier,
			Scope:               rec.Scope,
			IncompatibleWith:    rec.IncompatibleWith,
		}
		entry.SavingsPct = entry.SavingsPercent()
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// requiredSet is the active recommendation-ID set a policy declares (its
// Resolved()=="required" tools), intersected with the catalog so an unknown tool
// id never toggles a non-existent method. It is the CURRENT/DESIRED active set the
// fleet delta compounds over.
func requiredSet(p policy.Policy, cat []snapshot.CatalogEntry) map[string]bool {
	known := map[string]bool{}
	for _, e := range cat {
		known[e.ID] = true
	}
	out := map[string]bool{}
	for _, t := range p.Tools {
		if t.Resolved() == policy.StateRequired && known[t.ID] {
			out[t.ID] = true
		}
	}
	return out
}
