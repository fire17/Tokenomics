package server

import (
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"sort"

	"tokenomics/internal/consent"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/store"
)

// knownComplianceCodes is the closed set of observe-only compliance codes the
// server accepts on a report (P18). Today the only one is the personal-account
// sensitivity gate: sensitive work run on an auth mode not in
// RequiredAuthForSensitive. The gate OBSERVES (stores + surfaces) — the
// account-switch/routing ENFORCEMENT is the adjacent SF SEAM-ROUTER and is NOT
// built here (CONSENT-008, DEFER-P5 D-1). An unrecognized code is dropped.
var knownComplianceCodes = map[string]bool{
	"sensitive-work-on-personal-auth": true,
}

// maxReportPlainBytes bounds the DECOMPRESSED report envelope. The wire body is
// already capped at 256KB by the middleware (RES-6); this second cap bounds the
// gunzip output so a compression bomb cannot balloon memory (P16). A real cr2
// report + consented subset is a few tens of KB.
const maxReportPlainBytes int64 = 4 << 20 // 4 MiB

// reportSubmission is the POST /v1/report body (gzip JSON). Report is the cr2
// policy.CentralReport carried VERBATIM (json.RawMessage → stored byte-faithful,
// never re-derived — RES-6). Fields is the flat consented snapshot subset (dotted
// keys, re-checked against server-side consent here — client filtering is not
// trusted as the sole gate). Skills is the device's skill roster (name+sha) so
// the response can list exactly the blobs the server lacks (VAL-REPORT-005).
type reportSubmission struct {
	Report json.RawMessage  `json:"report"`
	Fields map[string]any   `json:"fields"`
	Skills []reportSkillRef `json:"skills"`
	// Usage is the per-model token breakdown carried under the `usage` consent
	// scope. It is stored ONLY when the device grants `usage`; cost is DERIVED
	// server-side from it (PRIV-001), never sent by the agent.
	Usage []store.UsageRow `json:"usage,omitempty"`
	// Compliance are the agent-declared observe-only compliance codes (e.g.
	// sensitive-work-on-personal-auth). Unrecognized codes are dropped (CONSENT-008).
	Compliance []string `json:"compliance,omitempty"`
}

// reportSkillRef is one roster entry (no blob content — VAL-SRV-004).
type reportSkillRef struct {
	Name    string `json:"name"`
	Harness string `json:"harness"`
	SHA256  string `json:"sha256"`
}

// handleReport serves POST /v1/report (mTLS): it ingests a gzip cr2 CentralReport
// plus the consented snapshot subset, persists them VERBATIM keyed on the natural
// key (dev_id, generated_at) with NO server-side re-derivation of compliance or
// multipliers (RES-6, VAL-REPORT-001), re-checks each field's scope against the
// device's server-side consent rows and strips unconsented data (VAL-REPORT-002),
// tolerates an unknown/older schema_version with a log-and-ack (VAL-REPORT-004),
// and — when a skill roster is submitted — answers with the shas the server lacks
// so the agent uploads only new blobs (VAL-REPORT-005). Otherwise it returns 204.
//
// Idempotency is the natural key alone: re-POSTing the same (dev_id, generated_at)
// updates-or-noops the single row — NO Idempotency-Key header is used or required
// on this surface (VAL-IDEM-002, RES-11b).
func (s *Server) handleReport(w http.ResponseWriter, r *http.Request) {
	devID, ok := s.requireAgent(w, r)
	if !ok {
		return
	}

	// Read the (256KB-capped) wire body, then gunzip under a second bounded cap.
	raw, err := s.readReportBody(r)
	if err != nil {
		if isMaxBytesError(err) {
			writeError(w, r, http.StatusRequestEntityTooLarge, "report body exceeds size cap")
			return
		}
		if err == errReportTooLarge {
			writeError(w, r, http.StatusRequestEntityTooLarge, "decompressed report exceeds size cap")
			return
		}
		writeError(w, r, http.StatusBadRequest, "unreadable or malformed gzip body")
		return
	}

	var sub reportSubmission
	if err := json.Unmarshal(raw, &sub); err != nil {
		writeError(w, r, http.StatusBadRequest, "malformed report submission")
		return
	}
	if len(sub.Report) == 0 {
		writeError(w, r, http.StatusBadRequest, "report is required")
		return
	}

	// Decode the cr2 report LENIENTLY: unknown/newer fields are ignored, never
	// rejected — the version-tolerant ingest (VAL-REPORT-004). We store the raw
	// bytes verbatim and never recompute compliance/multipliers from them (RES-6).
	var cr policy.CentralReport
	if err := json.Unmarshal(sub.Report, &cr); err != nil {
		writeError(w, r, http.StatusBadRequest, "malformed cr report")
		return
	}
	if cr.GeneratedAt.IsZero() {
		writeError(w, r, http.StatusBadRequest, "report generated_at is required (natural key)")
		return
	}
	// Unknown/older schema_version ⇒ log + ack (not a hard rejection).
	if cr.SchemaVersion != policy.CentralReportSchemaVersion {
		s.log.InfoContext(r.Context(), "report schema_version tolerated",
			"dev_id", devID, "schema_version", cr.SchemaVersion,
			"known", policy.CentralReportSchemaVersion, "request_id", RequestID(r.Context()))
	}

	// ---- Server-side consent re-check (VAL-REPORT-002, P18) ----------------
	// Never trust client-side filtering as the sole gate: strip any field whose
	// consent scope this device has not granted, at ingest.
	granted, err := s.grantedScopeSet(r, devID)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "consent lookup failed")
		return
	}
	// The single redaction chokepoint (both-end enforcement): keep only allowlisted
	// fields whose scope is granted. A malicious/buggy agent that sent an
	// unconsented or NEVER-tier key has it stripped here (CONSENT-002, PRIV-*).
	consented := consent.Filter(sub.Fields, granted)

	// Usage rows are stored ONLY when the device grants `usage` — the structured
	// telemetry cost is derived from (PRIV-001). Ungranted ⇒ dropped at ingest.
	var usage []store.UsageRow
	if granted[store.ScopeUsage] {
		usage = sub.Usage
	}

	// Observe-only compliance codes: keep only recognized codes (CONSENT-008). No
	// consent gate — a compliance observation is surfaced regardless of telemetry
	// scopes; it carries no data, only a code.
	compliance := filterComplianceCodes(sub.Compliance)

	// ---- Persist VERBATIM under the natural key (no re-derivation) ---------
	effCur, effDes, delta := reportEff(cr, sub.Fields)
	rep := store.Report{
		DevID:       devID,
		Rev:         cr.Policy.Rev,
		GeneratedAt: cr.GeneratedAt,
		EffCurrent:  effCur,
		EffDesired:  effDes,
		DeltaRatio:  delta,
		Fields:      consented,
		Usage:       usage,
		Compliance:  compliance,
		Raw:         append([]byte(nil), sub.Report...), // byte-faithful copy
		Reconcile:   cr.Reconcile,
		ReceivedAt:  s.now(),
	}
	if _, err := s.store.UpsertReport(r.Context(), rep); err != nil {
		writeError(w, r, http.StatusInternalServerError, "report persist failed")
		return
	}

	// ---- Hostname redaction at ingest (PRIV-002) --------------------------
	// hostname reaches the store ONLY under inventory consent; without it the
	// hostname is never persisted and reads substitute dev_id. cr.Host.Hostname is
	// the agent-supplied value.
	if cr.Host.Hostname != "" && granted[store.ScopeInventory] {
		if err := s.store.SetDevHostname(r.Context(), devID, cr.Host.Hostname); err != nil &&
			err != store.ErrNotFound {
			writeError(w, r, http.StatusInternalServerError, "hostname persist failed")
			return
		}
	}

	// ---- Live heatboard propagation (VAL-FLEET-010 / RES-3b) ---------------
	// A fresh report changes one tile and the fleet aggregate: broadcast the
	// contract-shaped fleet-tile patch plus the recomputed summary so the SPA
	// updates without a refetch. Fire-and-forget — ingest success is already
	// persisted above.
	s.PublishDevPatch(r.Context(), devID)
	s.PublishFleetSummaryEvent(r.Context())

	// ---- Skill roster → missing-sha list (CAS dedupe, VAL-REPORT-005) ------
	// A roster present ⇒ answer 200 with exactly the shas the server LACKS so the
	// agent uploads only new blobs; a roster absent ⇒ the bare 204 accept.
	if len(sub.Skills) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	missing, err := s.missingSkillSHAs(r, sub.Skills)
	if err != nil {
		writeError(w, r, http.StatusInternalServerError, "skill roster reconcile failed")
		return
	}
	writeJSON(w, r, http.StatusOK, map[string]any{"missing_skills": missing})
}

// errReportTooLarge marks a gunzip output that overran the decompressed cap.
var errReportTooLarge = &reportError{"decompressed report too large"}

type reportError struct{ msg string }

func (e *reportError) Error() string { return e.msg }

// readReportBody reads the request body (already 256KB-capped by the middleware)
// and, when Content-Encoding is gzip, gunzips it under a bounded decompressed cap
// so a compression bomb cannot exhaust memory. A non-gzip body is read as-is.
func (s *Server) readReportBody(r *http.Request) ([]byte, error) {
	if r.Body == nil {
		return nil, io.EOF
	}
	if r.Header.Get("Content-Encoding") != "gzip" {
		return io.ReadAll(r.Body)
	}
	zr, err := gzip.NewReader(r.Body)
	if err != nil {
		return nil, err
	}
	defer zr.Close()
	// Read one byte past the cap to detect overrun without buffering unbounded.
	raw, err := io.ReadAll(io.LimitReader(zr, maxReportPlainBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > maxReportPlainBytes {
		return nil, errReportTooLarge
	}
	return raw, nil
}

// filterComplianceCodes returns the recognized, de-duplicated compliance codes in
// stable order — the observe-only gate keeps only known codes (CONSENT-008).
func filterComplianceCodes(codes []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, c := range codes {
		if !knownComplianceCodes[c] || seen[c] {
			continue
		}
		seen[c] = true
		out = append(out, c)
	}
	sort.Strings(out)
	if len(out) == 0 {
		return nil
	}
	return out
}

// grantedScopeSet returns the set of consent scopes the device currently grants.
func (s *Server) grantedScopeSet(r *http.Request, devID string) (map[string]bool, error) {
	consents, err := s.store.Consents(r.Context(), devID)
	if err != nil {
		return nil, err
	}
	granted := map[string]bool{}
	for _, c := range consents {
		if c.Granted() {
			granted[c.Scope] = true
		}
	}
	return granted, nil
}

// missingSkillSHAs returns, sorted and de-duplicated, the roster shas the server
// does NOT already hold in its CAS — the exact set the agent must upload. A sha
// the server already has is omitted (zero re-upload / re-encrypt, VAL-REPORT-005).
func (s *Server) missingSkillSHAs(r *http.Request, roster []reportSkillRef) ([]string, error) {
	seen := map[string]bool{}
	missing := []string{}
	for _, sk := range roster {
		if sk.SHA256 == "" || seen[sk.SHA256] {
			continue
		}
		seen[sk.SHA256] = true
		has, err := s.store.HasBlob(r.Context(), sk.SHA256)
		if err != nil {
			return nil, err
		}
		if !has {
			missing = append(missing, sk.SHA256)
		}
	}
	sort.Strings(missing)
	return missing, nil
}

// reportEff lifts the effective-multiplier trio from the SUBMITTED report — never
// recomputed (RES-6). The embedded reconcile brief is authoritative when present
// (the apply path); otherwise the economics.report.* fields carry them (the
// report-only path). Absent both, they are zero.
func reportEff(cr policy.CentralReport, fields map[string]any) (effCur, effDes, delta float64) {
	if cr.Reconcile != nil {
		return cr.Reconcile.EffCurrent, cr.Reconcile.EffDesired, cr.Reconcile.Delta
	}
	return floatField(fields, "economics.report.eff_current"),
		floatField(fields, "economics.report.eff_desired"),
		floatField(fields, "economics.report.delta_ratio")
}

// floatField reads a JSON number field as float64 (0 when absent/other type).
func floatField(fields map[string]any, key string) float64 {
	switch v := fields[key].(type) {
	case float64:
		return v
	case json.Number:
		f, _ := v.Float64()
		return f
	case int:
		return float64(v)
	case int64:
		return float64(v)
	default:
		return 0
	}
}
