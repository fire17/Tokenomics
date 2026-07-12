package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"sort"
	"time"

	"tokenomics/internal/consent"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
)

// runAgentPush implements `tokenomics agent push` — the device-side telemetry
// SENDER (GAP-001, the client counterpart to POST /v1/report). Where `agent
// report` is a dry-run that PRINTS the consent-filtered payload, `push` actually
// transmits it: it builds a real cr2 CentralReport, gathers the candidate report
// fields, passes them through the SAME consent chokepoint so only granted-scope
// data ever leaves the device (CONSENT-001; the server re-checks — both-end
// enforcement), gzip-POSTs the {report, fields} submission over the enrolled mTLS
// client, and reports the server's acceptance (204) or missing-skill roster (200).
//
// It mirrors `agent sync`'s transport discipline: the 7-day offline-grace gate
// makes ZERO network calls once the device cert is long-expired (VAL-SEC-005), and
// it reuses agentClient (pinned mTLS when enrolled; the --dev-auth seam otherwise).
// Exit: 0 clean (sent or read-only-local or --dry-run), 1 transport/build error,
// 2 usage.
func runAgentPush(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics agent push", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		server     string
		stateDir   string
		consentDir string
		policyPath string
		provider   string
		fieldsFile string
		usageFile  string
		devID      string
		insecure   bool
		dryRun     bool
	)
	fs.StringVar(&server, "server", "", "control-plane base URL, e.g. https://host:8443 (required unless --dry-run)")
	fs.StringVar(&stateDir, "state", "", "enrolled agent state dir holding dev.crt/key for mTLS (default: <config>/agent)")
	fs.StringVar(&consentDir, "dir", "", "device consent dir holding consents.json (default: same as --state)")
	fs.StringVar(&policyPath, "policy", "", "desired-tool policy path (default: ./tokenomic_choices.yml then <config>; absent → empty policy)")
	fs.StringVar(&provider, "provider", "", "usage data provider: native (default) or ccusage")
	fs.StringVar(&fieldsFile, "fields-file", "", "JSON map of candidate report fields (deterministic seam; default: assemble live)")
	fs.StringVar(&usageFile, "usage-file", "", "JSON array of per-model usage rows (deterministic seam; default: assemble live)")
	fs.StringVar(&devID, "dev-id", "", "dev id for the --dev-auth seam (real mTLS transport uses the client cert CN)")
	fs.BoolVar(&insecure, "insecure", false, "skip TLS verification (dev/test only; real transport pins server SPKI + mTLS)")
	fs.BoolVar(&dryRun, "dry-run", false, "build + print the exact wire submission (report + consented fields) without sending")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `tokenomics agent push — send the consent-filtered cr2 report to the control plane

Usage:
  tokenomics agent push --server https://host:8443 [--state DIR] [--dir DIR] [flags]
  tokenomics agent push --dry-run [--fields-file F]   # build + print, never send

Builds a cr2 CentralReport, keeps only the report fields whose consent scope this
device grants (CONSENT-001; the server re-checks at ingest), and gzip-POSTs the
submission to POST /v1/report over the enrolled mTLS client. 204 = accepted.`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if !dryRun && server == "" {
		fmt.Fprintln(stderr, "tokenomics agent push: --server is required (or use --dry-run)")
		return 2
	}

	// Identity + consent live in the same dir by default (enroll writes dev.crt/key
	// there and consents.json beside them). --dir overrides the consent location.
	if stateDir == "" {
		d, err := agentStateDir()
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics agent push: config dir: %v\n", err)
			return 1
		}
		stateDir = d
	}
	if consentDir == "" {
		consentDir = stateDir
	}

	// Consult consents.json BEFORE collecting anything (CONSENT-001).
	local, err := consent.Load(consentDir)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent push: %v\n", err)
		return 1
	}

	// Build the candidate fields, then apply the agent-side chokepoint: only
	// allowlisted fields whose scope is granted survive onto the wire.
	candidate, err := collectCandidateFields(fieldsFile, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent push: %v\n", err)
		return 1
	}
	fields := local.Collect(candidate)

	// Build a REAL cr2 CentralReport (the exact shape POST /v1/report requires,
	// with a non-zero generated_at natural key). A missing desired-policy is not
	// fatal — telemetry is still valid with an empty policy (source "none").
	reportBytes, code, ok := buildPushReport(policyPath, provider, stderr)
	if !ok {
		return code
	}

	sub := map[string]any{
		"report": json.RawMessage(reportBytes),
		"fields": fields,
	}

	// Per-model usage rows are `usage`-scoped structured telemetry (the fleet
	// timeseries derives by_model + cost from them). Attach them ONLY when this
	// device grants `usage` — the same agent-side chokepoint the field allowlist
	// obeys (CONSENT-001; the server re-checks at ingest). Absent the grant, or
	// with no measured per-model usage, the submission stays thin (scalar-only).
	if rows, rerr := collectUsageRows(usageFile, provider, stderr); rerr != nil {
		fmt.Fprintf(stderr, "tokenomics agent push: %v\n", rerr)
		return 1
	} else if len(rows) > 0 && local.Granted(consent.ScopeUsage) {
		sub["usage"] = rows
	}

	if dryRun {
		payload := map[string]any{
			"consents_consulted": local.SortedGranted(),
			"submission":         sub,
		}
		b, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics agent push: marshal: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(b))
		return 0
	}

	return transmitReportSubmission(server, stateDir, devID, insecure, sub, local.SortedGranted(), stdout, stderr)
}

// pushCentralReport transmits an ALREADY-BUILT cr2 CentralReport (canonical
// JSON) through the exact `agent push` pipeline: the consent chokepoint gathers
// and filters the candidate fields, the offline-grace gate still applies, and
// the {report, fields} submission is gzip-POSTed to POST /v1/report. It is the
// resident `agent run` loop's auto-report sender (VAL-AGENT-RUN-001): after a
// converged apply the loop pushes the apply-built report — whose .Reconcile
// brief the server's report.go ingests — so the fleet console sees observable
// convergence, not just re-stated policy.
func pushCentralReport(server, stateDir, consentDir, devID string, insecure bool, reportBytes []byte, stdout, stderr *os.File) int {
	local, err := consent.Load(consentDir)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent push: %v\n", err)
		return 1
	}
	candidate, err := collectCandidateFields("", stderr)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent push: %v\n", err)
		return 1
	}
	sub := map[string]any{
		"report": json.RawMessage(reportBytes),
		"fields": local.Collect(candidate),
	}
	// Same usage-scope chokepoint as runAgentPush: the resident loop attaches live
	// per-model rows only when this device grants `usage` (CONSENT-001).
	if rows, rerr := collectUsageRows("", "", stderr); rerr == nil && len(rows) > 0 && local.Granted(consent.ScopeUsage) {
		sub["usage"] = rows
	}
	return transmitReportSubmission(server, stateDir, devID, insecure, sub, local.SortedGranted(), stdout, stderr)
}

// transmitReportSubmission is the shared network half of `agent push` and the
// resident loop's pushCentralReport: offline-grace gate, gzip, enrolled-mTLS (or
// dev-seam) POST /v1/report, and honest status lines for 204/200/other.
func transmitReportSubmission(server, stateDir, devID string, insecure bool, sub map[string]any, granted []string, stdout, stderr *os.File) int {
	// Offline-grace gate (VAL-SEC-005, DESIGN §10): once the device cert has been
	// expired past the 7-day grace, go read-only-local and make ZERO network calls.
	if roLocal, until := graceExceeded(stateDir, agentNow()); roLocal {
		printSyncStatus(stdout, map[string]any{
			"code": "read-only-local", "reason": "cert expired past 7-day offline grace",
			"grace_ended": until.UTC().Format(time.RFC3339), "pushed": false,
		})
		return 0
	}

	body, err := json.Marshal(sub)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent push: marshal: %v\n", err)
		return 1
	}
	gz, err := gzipBytes(body)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent push: gzip: %v\n", err)
		return 1
	}

	client, err := agentClient(stateDir, insecure, 15*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: agent transport: %v\n", err)
		return 1
	}
	res, err := doWithRetry(client, func() (*http.Request, error) {
		req, err := http.NewRequest(http.MethodPost, server+"/v1/report", bytes.NewReader(gz))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Content-Encoding", "gzip")
		if devID != "" {
			req.Header.Set("X-Dev-ID", devID)
		}
		return req, nil
	}, agentRetryAttempts, agentRetryBackoff)
	if err != nil {
		printSyncStatus(stdout, map[string]any{"code": "error", "reason": err.Error(), "pushed": false})
		return 1
	}
	defer res.Body.Close()

	switch res.StatusCode {
	case http.StatusNoContent:
		printSyncStatus(stdout, map[string]any{
			"code": "ok", "pushed": true, "consents_consulted": granted,
		})
		return 0
	case http.StatusOK:
		var body200 struct {
			MissingSkills []string `json:"missing_skills"`
		}
		_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&body200)
		printSyncStatus(stdout, map[string]any{
			"code": "ok", "pushed": true, "missing_skills": body200.MissingSkills,
			"consents_consulted": granted,
		})
		return 0
	default:
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		printSyncStatus(stdout, map[string]any{
			"code": "error", "status": res.StatusCode, "reason": string(msg), "pushed": false,
		})
		return 1
	}
}

// buildPushReport assembles a cr2 CentralReport and returns its canonical JSON.
// It reuses the exact policy→snapshot→BuildCentralReport chain the `policy` verb
// runs (headless.go), except a missing desired-policy is tolerated (empty policy,
// source "none") so a device can report telemetry without a configured policy. On
// success it returns (bytes, 0, true); on a real failure (bad --policy, snapshot
// assembly error) it returns the exit code and false.
func buildPushReport(policyPath, provider string, stderr *os.File) ([]byte, int, bool) {
	var (
		pol    policy.Policy
		source = "none"
	)
	resolved, rerr := policy.Resolve(policyPath)
	if rerr == nil {
		// A resolvable path (explicit --policy verbatim, or a found default): a bad
		// file is a hard error so a typo'd --policy never silently sends empty.
		p, lerr := policy.Load(resolved)
		if lerr != nil {
			fmt.Fprintf(stderr, "tokenomics agent push: %v\n", lerr)
			return nil, 1, false
		}
		pol, source = p, resolved
	}
	// rerr != nil ⇒ no --policy and no default file found: keep the empty policy.

	snap, code, ok := assembleSnapshot(provider, stderr)
	if !ok {
		return nil, code, false
	}
	report := policy.BuildCentralReport(pol, source, snap, headlessNow())
	b, err := report.JSON()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent push: build report: %v\n", err)
		return nil, 1, false
	}
	return b, 0, true
}

// pushUsageRow is one per-model token tally carried as the submission's top-level
// `usage` array — the structured telemetry the fleet timeseries derives by_model
// and cost from (PRIV-001: cost is DERIVED server-side, never sent). Its JSON is a
// byte-for-byte mirror of store.UsageRow (the shape POST /v1/report unmarshals); it
// is duplicated here rather than importing internal/store so the CLI binary does
// not link the server's SQLite-backed store just to name the wire shape.
// usage_shape_test.go pins the JSON parity so the two can never drift.
type pushUsageRow struct {
	Model              string `json:"model"`
	InputTokens        int64  `json:"input_tokens"`
	OutputTokens       int64  `json:"output_tokens"`
	CacheReadTokens    int64  `json:"cache_read_tokens,omitempty"`
	CacheWrite5mTokens int64  `json:"cache_write_5m_tokens,omitempty"`
	CacheWrite1hTokens int64  `json:"cache_write_1h_tokens,omitempty"`
}

// collectUsageRows returns the per-model usage rows to carry as the submission's
// top-level `usage` array. With --usage-file it reads a JSON array (the
// deterministic seam, mirroring --fields-file); otherwise it assembles a live
// snapshot and aggregates its per-model usage. Assembly failure yields no rows
// (best-effort telemetry — the report itself is built separately with its own
// error handling), never an aborted push. The caller applies the `usage` consent
// gate before anything crosses the wire (CONSENT-001).
func collectUsageRows(usageFile, provider string, stderr *os.File) ([]pushUsageRow, error) {
	if usageFile != "" {
		b, err := os.ReadFile(usageFile)
		if err != nil {
			return nil, fmt.Errorf("read usage-file: %w", err)
		}
		var rows []pushUsageRow
		if err := json.Unmarshal(b, &rows); err != nil {
			return nil, fmt.Errorf("parse usage-file: %w", err)
		}
		return rows, nil
	}
	snap, _, ok := assembleSnapshot(provider, stderr)
	if !ok {
		return nil, nil
	}
	return usageRowsFromSnapshot(snap), nil
}

// usageRowsFromSnapshot aggregates the snapshot's per-harness, per-model usage into
// one row per model (summed across harnesses AND effort levels), sorted by model
// for a deterministic wire order. Cache-CREATION tokens are folded into the 5m
// write tier — the exact convention the engine's own cost path applies when a
// record carries only a combined creation count (economics/cost.go) — so a
// server-side cost re-derivation matches the device's local figure. A model with
// zero tokens is omitted (honest empty, never a fabricated zero row).
func usageRowsFromSnapshot(snap snapshot.Snapshot) []pushUsageRow {
	agg := map[string]*pushUsageRow{}
	for _, h := range snap.Harnesses {
		for _, m := range h.Models {
			if m.Model == "" {
				continue
			}
			row := agg[m.Model]
			if row == nil {
				row = &pushUsageRow{Model: m.Model}
				agg[m.Model] = row
			}
			row.InputTokens += m.Tokens.InputTokens
			row.OutputTokens += m.Tokens.OutputTokens
			row.CacheReadTokens += m.Tokens.CacheReadTokens
			row.CacheWrite5mTokens += m.Tokens.CacheCreationTokens
		}
	}
	models := make([]string, 0, len(agg))
	for model := range agg {
		models = append(models, model)
	}
	sort.Strings(models)
	out := make([]pushUsageRow, 0, len(models))
	for _, model := range models {
		r := agg[model]
		if r.InputTokens+r.OutputTokens+r.CacheReadTokens+r.CacheWrite5mTokens+r.CacheWrite1hTokens == 0 {
			continue
		}
		out = append(out, *r)
	}
	return out
}

// gzipBytes returns b gzip-compressed — the Content-Encoding: gzip body POST
// /v1/report expects (256KB wire cap, gunzipped under a bounded server cap).
func gzipBytes(b []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(b); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
