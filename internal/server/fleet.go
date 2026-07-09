package server

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"tokenomics/internal/consent"
	"tokenomics/internal/core/config"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/store"
	"tokenomics/internal/wire"
)

// handleFleetVersions answers GET /v1/fleet/versions with the server-pre-
// aggregated version-drift histogram (VAL-SRV-011). The aggregation is computed
// off the denormalized dev columns, off the per-request hot path; the SPA renders
// it without re-deriving. Served with an ETag for conditional GETs (304).
//
// Pagination is ADDITIVE (VAL-PAGINATION-001): the default (no ?limit=) response is
// the full histogram with its 304/ETag fast path unchanged. A ?limit= caller opts
// into a bounded bucket page plus a next_cursor; `total` and `etag` still describe
// the FULL bucket set (the ETag is content-addressed over every bucket, so it stays
// a stable conditional-GET validator regardless of the page window), so the
// histogram's aggregate totals never skew across pages.
func (s *Server) handleFleetVersions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}
	hist, err := s.store.VersionHistogram(r.Context())
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "histogram failed")
		return
	}
	if match := r.Header.Get("If-None-Match"); match != "" && match == hist.ETag {
		w.Header().Set("ETag", hist.ETag)
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", hist.ETag)
	w.Header().Set("Cache-Control", "no-cache")
	// Default: full histogram (back-compat). A ?limit= caller pages the bucket list;
	// total/etag remain full-set descriptors.
	if !r.URL.Query().Has("limit") {
		writeJSON(w, r, http.StatusOK, hist)
		return
	}
	off, lim := pageParams(r)
	page, next := pageSlice(hist.Buckets, off, lim)
	writeJSON(w, r, http.StatusOK, map[string]any{
		"buckets":     page,
		"total":       hist.Total,
		"etag":        hist.ETag,
		"next_cursor": next,
	})
}

// handleInventory answers GET /v1/inventory/{dev} with the device's snapshot
// subset + compliance + usage projection, bounded STRICTLY to the
// wire.ReportFields allowlist AND to the scopes the device currently consents to
// (VAL-SRV-012, RES-8). It never surfaces a NEVER field: secret values,
// harnesses[].path, raw text, or hostname without inventory consent.
func (s *Server) handleInventory(w http.ResponseWriter, r *http.Request) {
	p, ok := s.require(w, r, CapReadFleet)
	if !ok {
		return
	}
	devID := r.PathValue("dev")
	dev, err := s.store.Dev(r.Context(), devID)
	if err != nil {
		writeError(w, r, http.StatusNotFound, "device not found")
		return
	}

	// Which scopes has this device granted?
	granted := map[string]bool{}
	consents, err := s.store.Consents(r.Context(), devID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "consent lookup failed")
		return
	}
	for _, c := range consents {
		if c.Granted() {
			granted[c.Scope] = true
		}
	}

	fields := map[string]any{}
	var compliance []string
	rep, err := s.store.LatestReport(r.Context(), devID)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeError(w, r, http.StatusInternalServerError, "report lookup failed")
		return
	}
	if err == nil {
		// The single egress chokepoint: keep only allowlisted fields whose scope is
		// granted. A planted secret.* key or an ungranted scope never passes.
		fields = consent.Filter(rep.Fields, granted)
		// Observe-only compliance codes (e.g. sensitive-work-on-personal-auth) are
		// surfaced here for the fleet/inventory read (CONSENT-008).
		compliance = rep.Compliance
	}

	// hostname is inventory-consent-gated and only ever exposed as the allowlisted
	// inventory.hostname key; without inventory consent it is redacted to dev_id.
	if granted[store.ScopeInventory] && dev.Hostname != "" && wire.AllowedField("inventory.hostname") {
		fields["inventory.hostname"] = dev.Hostname
	}

	// AUDITOR PII carve-out (DESIGN §7, P18, VAL-AUDIT-005): a read-only auditor
	// sees aggregate/compliance data only — per-dev RAW PII (raw usage rows and the
	// hostname) is filtered out server-side, even when the DEVICE consented to it.
	// A full Admin still sees the raw per-dev data.
	if isAuditor(p) {
		stripAuditorPII(fields)
	}

	// Per-dev usage + DERIVED cost (VAL-FLEET-029/032): surfaced ONLY under `usage`
	// consent, and NEVER to a read-only auditor (per-dev raw usage is PII). Cost is
	// derived server-side from consented tokens (PRIV-001); when a model is unpriced
	// the cost is OMITTED, never a fabricated zero — the SPA renders "—".
	var usage *devUsage
	if err == nil && granted[store.ScopeUsage] && !isAuditor(p) {
		usage = buildDevUsage(rep)
	}

	// Per-dev compliance report (VAL-FLEET-020, RES-5): the cr2 policy.CentralReport
	// the compliance panel decodes. It carries ONLY the per-rec compliance verdicts
	// (RecOutcome) + violations — no PII, no secrets. The economics multipliers the
	// reconcile brief also holds are economics-scoped, so they are zeroed unless the
	// device grants `economics` (keeps the inventory read ReportFields-bounded).
	var complianceReport *policy.CentralReport
	if err == nil && rep.Reconcile != nil {
		complianceReport = buildComplianceReport(rep, granted[store.ScopeEconomics])
	}

	out := map[string]any{
		"dev_id":     devID,
		"scopes":     grantedScopes(granted),
		"fields":     fields,
		"compliance": compliance,
	}
	// Structured system + harness inventory for the per-dev drill (VAL-FLEET-021,
	// §B "exactly which version, system info, harness info"). Surfaced ONLY under
	// inventory consent, and NEVER the NEVER-tier harnesses[].path (leaks username,
	// RES-8 / VAL-SRV-012). name/present/version/auth_mode/plan are inventory-scope
	// allowlisted; os/arch/versions are the denormalized Dev columns.
	if granted[store.ScopeInventory] {
		out["system"] = invSystem{OS: dev.OS, Arch: dev.Arch, AgentVer: dev.AgentVer, CLIVer: dev.CLIVer}
		out["harnesses"] = devHarnessList(dev)
	}
	if usage != nil {
		out["usage"] = usage
	}
	if complianceReport != nil {
		out["compliance_report"] = complianceReport
	}
	writeJSON(w, r, http.StatusOK, out)
}

// invSystem is the per-dev system inventory the drill's SystemHarnessPanel renders
// (VAL-FLEET-021): the OS/arch + agent/cli versions, off the denormalized Dev row.
type invSystem struct {
	OS       string `json:"os"`
	Arch     string `json:"arch"`
	AgentVer string `json:"agent_ver"`
	CLIVer   string `json:"cli_ver"`
}

// invHarness is one harness row of the per-dev inventory (VAL-FLEET-021). It
// carries name + present + version (+ the allowlisted auth_mode/plan) — NEVER the
// harnesses[].path, which is the username-leaking NEVER-tier field (RES-8).
type invHarness struct {
	Name     string `json:"name"`
	Present  bool   `json:"present"`
	Version  string `json:"version"`
	AuthMode string `json:"auth_mode,omitempty"`
	Plan     string `json:"plan,omitempty"`
}

// devHarnessList projects a device's harnesses to the allowlisted inventory shape
// (drops path). Always a non-nil slice so the JSON is an array, not null.
func devHarnessList(dev store.Dev) []invHarness {
	out := make([]invHarness, 0, len(dev.Harnesses))
	for _, h := range dev.Harnesses {
		out = append(out, invHarness{
			Name: h.Name, Present: h.Present, Version: h.Version,
			AuthMode: h.AuthMode, Plan: h.Plan,
		})
	}
	return out
}

// devModelUsage is one per-model row of a device's usage block. Cost is a pointer
// so an UNPRICED model omits it entirely (honest "—", never a fabricated zero).
type devModelUsage struct {
	Model        string       `json:"model"`
	InputTokens  int64        `json:"input_tokens"`
	OutputTokens int64        `json:"output_tokens"`
	TotalTokens  int64        `json:"total_tokens"`
	Cost         *moneyAmount `json:"cost,omitempty"`
}

// devUsage is a device's usage+cost projection over its latest reported window
// (VAL-FLEET-029). AsOf is the report's generated_at — the honest window marker.
// Cost is a pointer: when NO model in the window is priceable it is omitted so the
// SPA renders "—" rather than $0 (P13).
type devUsage struct {
	AsOf        time.Time       `json:"as_of"`
	TotalTokens int64           `json:"total_tokens"`
	ByModel     []devModelUsage `json:"by_model"`
	Cost        *moneyAmount    `json:"cost,omitempty"`
}

// buildDevUsage projects a device's stored usage rows into the usage block,
// deriving per-model + total cost server-side (PRIV-001). A model config.CostUSD
// cannot price contributes tokens but NO cost figure — total cost stays absent
// until at least one priceable model is present.
func buildDevUsage(rep store.Report) *devUsage {
	if len(rep.Usage) == 0 {
		return &devUsage{AsOf: rep.GeneratedAt, ByModel: []devModelUsage{}}
	}
	now := usageNow(rep)
	du := &devUsage{AsOf: rep.GeneratedAt, ByModel: make([]devModelUsage, 0, len(rep.Usage))}
	var totalCost float64
	var anyPriced bool
	for _, row := range rep.Usage {
		u := config.Usage{
			InputTokens:        row.InputTokens,
			OutputTokens:       row.OutputTokens,
			CacheReadTokens:    row.CacheReadTokens,
			CacheWrite5mTokens: row.CacheWrite5mTokens,
			CacheWrite1hTokens: row.CacheWrite1hTokens,
		}
		tokens := row.InputTokens + row.OutputTokens + row.CacheReadTokens +
			row.CacheWrite5mTokens + row.CacheWrite1hTokens
		m := devModelUsage{
			Model: row.Model, InputTokens: row.InputTokens,
			OutputTokens: row.OutputTokens, TotalTokens: tokens,
		}
		if cost, cerr := usageCostConfig.CostUSD(row.Model, now, u, config.CostOptions{}); cerr == nil {
			m.Cost = &moneyAmount{Amount: cost, Currency: "USD"}
			totalCost += cost
			anyPriced = true
		}
		du.ByModel = append(du.ByModel, m)
		du.TotalTokens += tokens
	}
	if anyPriced {
		du.Cost = &moneyAmount{Amount: totalCost, Currency: "USD"}
	}
	return du
}

// usageNow returns the timestamp to price a report's usage against — its
// generated_at when set (deterministic), else the server clock.
func usageNow(rep store.Report) time.Time {
	if !rep.GeneratedAt.IsZero() {
		return rep.GeneratedAt
	}
	return time.Now().UTC()
}

// buildComplianceReport wraps a stored reconcile brief in a cr2 CentralReport for
// the compliance panel (VAL-FLEET-020). It surfaces the per-rec compliance
// verdicts (RecOutcome) + violations; the brief's economics multipliers are
// zeroed unless `economics` is consented, keeping the inventory read bounded.
func buildComplianceReport(rep store.Report, economics bool) *policy.CentralReport {
	brief := *rep.Reconcile // shallow copy — we only zero scalar economics fields
	if !economics {
		brief.EffCurrent = 0
		brief.EffDesired = 0
		brief.Delta = 0
		brief.Formula = ""
	}
	return &policy.CentralReport{
		SchemaVersion: policy.CentralReportSchemaVersion,
		GeneratedAt:   rep.GeneratedAt,
		Reconcile:     &brief,
	}
}

// stripAuditorPII removes per-dev raw PII from an inventory field map for the
// auditor carve-out: the raw `usage.*` rows and the `inventory.hostname` value.
// Aggregate/compliance fields (economics.*, inventory.system.*, agent/cli ver)
// remain (VAL-AUDIT-005).
func stripAuditorPII(fields map[string]any) {
	for k := range fields {
		if k == "inventory.hostname" || strings.HasPrefix(k, "usage.") {
			delete(fields, k)
		}
	}
}

// grantedScopes returns the granted scope names in the canonical ReportScopes
// order for a stable transcript.
func grantedScopes(granted map[string]bool) []string {
	out := []string{}
	for _, s := range wire.ReportScopes {
		if granted[s] {
			out = append(out, s)
		}
	}
	return out
}
