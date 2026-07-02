package wire

import "strings"

// ReportScopes are the five consent scopes that gate the telemetry allowlist
// tiers (DESIGN §9 / RES-8). Every ReportFields entry is prefixed by exactly one
// of these — the enumeration partitions cleanly by scope with no catch-all.
var ReportScopes = [...]string{
	"inventory",
	"economics",
	"usage",
	"skills.list",
	"skills.content",
}

// ReportFields is the single privacy chokepoint: the ENUMERATED, field-by-field
// telemetry allowlist (DESIGN §9 / RES-8, P18). Nothing outside this set ever
// leaves the machine. There is NO wildcard/catch-all entry. Each entry is a
// scope-prefixed dotted path; the scope prefix is the consent tier that gates it.
//
// Structurally EXCLUDED (the NEVER tier — never appears here): secret values /
// API keys / keychain contents; harnesses[].path (leaks username); raw
// prompt/response text; file contents; env-var values; Organization free-text.
//
// Cost is server-DERIVED from consented usage tokens (config.CostUSD); it is NOT
// a ReportField and adds no entry (RES-8). Adding a field here must fail
// TestReportFieldsAllowlist until the golden + a version bump land.
var ReportFields = [...]string{
	// ---- inventory (enroll-implied) ------------------------------------------
	"inventory.system.os",
	"inventory.system.arch",
	"inventory.system.tool_version",
	"inventory.system.go_version",
	"inventory.harnesses.name",
	"inventory.harnesses.present",
	"inventory.harnesses.version",
	"inventory.harnesses.auth_mode",
	"inventory.harnesses.plan",
	"inventory.detection.methods",
	"inventory.detection.plan_confidence",
	"inventory.agent_ver",
	"inventory.cli_ver",
	"inventory.hostname", // ONLY if inventory-consented, else redacted to dev_id

	// ---- economics (opt-in) --------------------------------------------------
	"economics.rating.score",
	"economics.rating.grade",
	"economics.rating.tokenomics_multiplier",
	"economics.rating.components",
	"economics.savings",
	"economics.windows.day",
	"economics.windows.week",
	"economics.windows.month",
	"economics.windows.total",
	"economics.wasted_pct",
	"economics.report.eff_current",
	"economics.report.eff_desired",
	"economics.report.delta_ratio",
	"economics.report.per_rec_compliance",

	// ---- usage (opt-in explicit) ---------------------------------------------
	"usage.daily_series",
	"usage.daily_drivers.models",
	"usage.daily_drivers.efforts",
	"usage.records.harness",
	"usage.records.model",
	"usage.records.effort",
	"usage.records.service_tier",
	"usage.records.speed",
	"usage.records.timestamp",
	"usage.records.token_counts",
	"usage.records.total",

	// ---- skills.list (opt-in explicit) ---------------------------------------
	"skills.list.name",
	"skills.list.sha256",

	// ---- skills.content (opt-in explicit) ------------------------------------
	"skills.content.blob",
}

// reportFieldSet is the O(1) membership index over ReportFields.
var reportFieldSet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(ReportFields))
	for _, f := range ReportFields {
		m[f] = struct{}{}
	}
	return m
}()

// AllowedField reports whether field is in the ReportFields allowlist. It is the
// chokepoint predicate — a report emitter MUST drop any field for which this is
// false.
func AllowedField(field string) bool {
	_, ok := reportFieldSet[field]
	return ok
}

// FieldScope returns the consent scope that gates field and whether field is a
// recognized allowlist entry. It matches the most specific scope (so
// "skills.content.blob" resolves to "skills.content", not "skills").
func FieldScope(field string) (scope string, ok bool) {
	if !AllowedField(field) {
		return "", false
	}
	best := ""
	for _, s := range ReportScopes {
		if field == s || strings.HasPrefix(field, s+".") {
			if len(s) > len(best) {
				best = s
			}
		}
	}
	if best == "" {
		return "", false
	}
	return best, true
}

// FilterReport is the serialization chokepoint: it returns a copy of fields
// containing ONLY allowlisted keys, dropping everything else (including every
// NEVER-tier key). A report built from a full snapshot passed through this emits
// no key outside ReportFields (VAL-WIRE-006).
func FilterReport(fields map[string]any) map[string]any {
	out := make(map[string]any, len(fields))
	for k, v := range fields {
		if AllowedField(k) {
			out[k] = v
		}
	}
	return out
}
