package server

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"time"

	"tokenomics/internal/core/policy"
)

// openAPIVersion is the OpenAPI spec version the document declares.
const openAPIVersion = "3.0.3"

// adminRoutePaths is the enumerated /v1 surface the OpenAPI document describes
// (RES-22). It is the single source the SPA reads to generate its typed client +
// SchemaForm. Wildcards use the OpenAPI {param} form. Kept in lockstep with
// routes(): every live route has an entry here (openapi_test guards drift).
var adminRoutePaths = []openAPIPath{
	{"/v1/healthz", "get", "Liveness/readiness probe (unauthenticated)."},
	{"/v1/openapi.json", "get", "This OpenAPI document (RES-22)."},
	{"/v1/fleet/events", "get", "Admin fleet-events SSE stream."},
	{"/v1/fleet/versions", "get", "Pre-aggregated version-drift histogram."},
	{"/v1/fleet/usage/timeseries", "get", "Fleet usage/cost time series over ?from/?to/?bucket, with coverage metadata."},
	{"/v1/inventory/{dev}", "get", "Per-device consented inventory subset."},
	{"/v1/inbox", "get", "Agent inbox pull (mTLS)."},
	{"/v1/outbox", "post", "Agent outbox send (mTLS); dedupes on client_uuid."},
	{"/v1/nudge", "get", "Agent nudge SSE stream (mTLS)."},
	{"/v1/friends", "get", "Agent authoritative friend-edge read (mTLS)."},
	{"/v1/report", "post", "Agent central-report ingest (mTLS); cr2, natural-key idempotent."},
	{"/v1/devs/{id}/skills", "get", "Device skill roster (no blob content)."},
	{"/v1/skills/{sha256}", "get", "Skill blob content (capability + consent gated)."},
	{"/v1/skills/{sha256}", "put", "Skill blob upload (streamed CAS, ≤5MB)."},
	{"/v1/suggestions/{id}/accept", "post", "Accept a config suggestion (writes an org-config-draft)."},
	{"/v1/suggestions/{id}/reject", "post", "Reject a config suggestion."},
	{"/v1/configs", "get", "List named configs + the org default."},
	{"/v1/configs", "post", "Save a policy as a content-addressed rev (dedupes)."},
	{"/v1/configs/{id}", "delete", "Delete a content-addressed config rev."},
	{"/v1/configs/{id}/preview", "post", "Preview the diff + fleet delta of an edited policy."},
	{"/v1/configs/{id}/default", "put", "Set the org default (four-eyes)."},
	{"/v1/configs/default", "delete", "Clear the org default (four-eyes)."},
	{"/v1/approvals", "get", "Pending four-eyes approval queue."},
	{"/v1/approvals/{id}/approve", "post", "Co-sign a four-eyes op."},
	{"/v1/approvals/{id}/reject", "post", "Reject a four-eyes op."},
	{"/v1/releases/{v}", "get", "Signed release pointer."},
	{"/v1/desired", "get", "Signed per-dev desired-state pull (ETag/304)."},
	{"/v1/trust", "get", "Root-signed trust-bundle fallback."},
	{"/v1/enroll", "post", "Device enrollment (token-authed)."},
	{"/v1/renew", "post", "Device cert renewal (mTLS-authed)."},
	{"/v1/enroll/token", "post", "Mint a single-use enrollment token."},
	{"/v1/enroll/tokens", "get", "List outstanding enrollment tokens."},
	{"/v1/enroll/token/{id}", "delete", "Revoke an enrollment token."},
	{"/v1/devs/{id}/revoke", "post", "Revoke/offboard a device: denylist its certs + purge friend edges/blocks."},

	// ---- Staged rollouts (pre-mission-003 routes, previously undescribed) ----
	{"/v1/rollouts", "post", "Create a staged ring/wave rollout (fleet-wide ⇒ four-eyes)."},
	{"/v1/rollouts", "get", "List rollouts (creation order)."},
	{"/v1/rollouts/{id}", "get", "Ring-by-ring rollout status."},
	{"/v1/rollouts/{id}/abort", "post", "Abort a rollout (halts + rolls back)."},

	// ---- Mission-003 v2-backend routes (W-FOUND; golden regen is W-SEAL's) ----
	{"/v1/plans", "get", "List the calling admin's Levers plans."},
	{"/v1/plans", "post", "Save a Levers plan for the calling admin."},
	{"/v1/plans/{id}", "get", "One of the caller's plans by id."},
	{"/v1/plans/{id}", "put", "Update one of the caller's plans."},
	{"/v1/plans/{id}", "delete", "Delete one of the caller's plans."},
	{"/v1/plans/{id}/compile", "post", "Compile a plan to a deployable policy config ({config_id, rev})."},
	{"/v1/teams", "get", "List teams (paged)."},
	{"/v1/teams", "post", "Create a team."},
	{"/v1/teams/{id}", "get", "One team by id."},
	{"/v1/teams/{id}", "put", "Rename a team."},
	{"/v1/teams/{id}", "delete", "Delete a team (member devices are honestly unassigned)."},
	{"/v1/devs/{id}/team", "put", "Assign a device to a team (the Dev.TeamID writer)."},
	{"/v1/devs/{id}/tags", "put", "Replace a device's tag set."},
	{"/v1/segments", "get", "List dynamic segments (paged)."},
	{"/v1/segments", "post", "Create a dynamic segment (closed, validated predicate)."},
	{"/v1/segments/{id}", "get", "One segment by id."},
	{"/v1/segments/{id}", "put", "Update a segment's name/predicate."},
	{"/v1/segments/{id}", "delete", "Delete a segment."},
	{"/v1/fleet/bulk/deploy", "post", "Bulk deploy over an explicit dev_id[] (per-device CanTarget; fleet-wide effect ⇒ four-eyes)."},
	{"/v1/fleet/bulk/revoke", "post", "Bulk revoke over an explicit dev_id[] (per-device CanTarget; fleet-wide effect ⇒ four-eyes)."},
	{"/v1/notifications", "get", "The calling admin's notification feed (paged, newest-first)."},
	{"/v1/notifications/{id}/read", "post", "Mark one of the caller's notifications read."},
	{"/v1/notifications/read-all", "post", "Mark the caller's whole feed read."},
	{"/v1/activity", "get", "Recent activity backfill (ids identical to the SSE event ids)."},
	{"/v1/org/settings", "get", "Org settings (sso stub, branding, retention, defaults; no audit_days, no secret)."},
	{"/v1/org/settings", "put", "Update org settings (sensitive set parks pending behind four-eyes)."},
	{"/v1/approvals/{id}/cancel", "post", "Requester-cancel of an own pending approval (withdraws, never applies)."},
	{"/v1/reports/receipt", "get", "Measured-only savings receipt over ?from/?to, audit-chain anchored."},
	{"/v1/reports/receipt/verify", "post", "Verify a supplied receipt artifact against its anchor (compute-only)."},
	{"/v1/fleet/anomalies", "get", "Spend-spike anomalies from per-device usage.daily_series."},
	{"/v1/fleet/usage/daily", "get", "Fleet per-day usage series (zero-fill disclosed, coverage-stamped)."},
	{"/v1/devs/{id}/usage/daily", "get", "One device's per-day usage trend (consent-gated)."},
	{"/v1/fleet/usage/unit", "get", "Unit economics: $/1M and $/active-day (no fabricated $/session)."},
	{"/v1/fleet/compliance", "get", "Fleet compliance from reconcile briefs agents actually push."},
	{"/v1/enroll/funnel", "get", "Enrollment funnel counts (uncomputable stages omitted)."},
	{"/v1/econ/catalog", "get", "The real econ method catalog with provenance marks (never ProvMeasured)."},
	{"/v1/econ/ledger", "get", "Provenance ledger: every band with its true mark + measurement gap."},
	{"/v1/fleet/nba", "get", "Fleet next-best-action from consented compliance posture (honest empty)."},
	{"/v1/rollouts/preview", "post", "Dry-run blast radius for a ring spec (writes nothing)."},
	{"/v1/rollouts/{id}/rollback", "post", "Manually roll a rollout back to the prior rev."},
}

// openAPIPath is one (path, method, summary) row of the described surface.
type openAPIPath struct {
	path    string
	method  string
	summary string
}

// handleOpenAPI serves GET /v1/openapi.json: a valid OpenAPI document covering
// every admin route and EMBEDDING the policy.Policy JSON-schema headless supplies,
// so the SPA generates its typed client + SchemaForm from this single source
// (RES-22, VAL-OPENAPI-001). Requires an authenticated admin (CapReadFleet).
func (s *Server) handleOpenAPI(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.require(w, r, CapReadFleet); !ok {
		return
	}

	paths := map[string]any{}
	for _, p := range adminRoutePaths {
		entry, ok := paths[p.path].(map[string]any)
		if !ok {
			entry = map[string]any{}
			paths[p.path] = entry
		}
		entry[p.method] = map[string]any{
			"summary":     p.summary,
			"operationId": operationID(p.method, p.path),
			"responses": map[string]any{
				"default": map[string]any{"description": "See DESIGN §; responses are JSON error envelopes on failure."},
			},
		}
	}

	doc := map[string]any{
		"openapi": openAPIVersion,
		"info": map[string]any{
			"title":       "Tokenomics control-plane API",
			"version":     "v1",
			"description": "The /v1 spine surface. The Policy component is the headless-owned policy.Policy JSON-schema (RES-22).",
		},
		"paths": paths,
		"components": map[string]any{
			"schemas": map[string]any{
				// The single source of truth for the SPA's policy SchemaForm.
				"Policy": jsonSchemaOf(reflect.TypeOf(policy.Policy{})),
			},
		},
	}

	writeJSON(w, r, http.StatusOK, doc)
}

// operationID builds a stable operationId from method+path (e.g. get_v1_configs).
func operationID(method, path string) string {
	repl := strings.NewReplacer("/", "_", "{", "", "}", "", ".", "_")
	return method + repl.Replace(path)
}

// jsonSchemaOf renders a JSON-Schema (OpenAPI dialect) for a Go type via
// reflection: structs → object+properties (json tags, omitempty→optional),
// slices/arrays → array+items, maps → object+additionalProperties, time.Time →
// string/date-time, []byte/json.RawMessage → string, pointers → the element
// (nullable). A type recursing onto its own path degrades to a bare object so the
// walk always terminates.
func jsonSchemaOf(t reflect.Type) map[string]any {
	return schemaWalk(t, map[reflect.Type]bool{})
}

var (
	timeType    = reflect.TypeOf(time.Time{})
	rawJSONType = reflect.TypeOf(json.RawMessage(nil))
)

func schemaWalk(t reflect.Type, onPath map[reflect.Type]bool) map[string]any {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t {
	case timeType:
		return map[string]any{"type": "string", "format": "date-time"}
	case rawJSONType:
		return map[string]any{"type": "string", "description": "opaque JSON payload"}
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 { // []byte → base64 string
			return map[string]any{"type": "string", "format": "byte"}
		}
		return map[string]any{"type": "array", "items": schemaWalk(t.Elem(), onPath)}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": schemaWalk(t.Elem(), onPath)}
	case reflect.Struct:
		if onPath[t] {
			return map[string]any{"type": "object"} // cycle guard
		}
		onPath[t] = true
		defer delete(onPath, t)
		props := map[string]any{}
		required := []string{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if f.PkgPath != "" { // unexported
				continue
			}
			name, omit, skip := jsonFieldName(f)
			if skip {
				continue
			}
			props[name] = schemaWalk(f.Type, onPath)
			if !omit && f.Type.Kind() != reflect.Pointer {
				required = append(required, name)
			}
		}
		schema := map[string]any{"type": "object", "properties": props}
		if len(required) > 0 {
			schema["required"] = required
		}
		return schema
	default:
		return map[string]any{"type": "object"}
	}
}

// jsonFieldName resolves a struct field's JSON property name and whether it is
// omitempty/skipped, honoring the `json:"-"` and `json:"name,omitempty"` tags.
func jsonFieldName(f reflect.StructField) (name string, omitempty, skip bool) {
	tag := f.Tag.Get("json")
	if tag == "-" {
		return "", false, true
	}
	name = f.Name
	if tag != "" {
		parts := strings.Split(tag, ",")
		if parts[0] != "" {
			name = parts[0]
		}
		for _, o := range parts[1:] {
			if o == "omitempty" {
				omitempty = true
			}
		}
	}
	return name, omitempty, false
}
