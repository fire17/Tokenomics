package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"runtime"

	"tokenomics/internal/consent"
)

// agentConsentDir resolves the directory holding the device's consents.json. It
// defaults to <config>/agent (the same identity dir enroll writes to) so the
// device's consent state lives beside its cert/key.
func agentConsentDir(dir string, stderr *os.File) (string, bool) {
	if dir != "" {
		return dir, true
	}
	d, err := agentStateDir()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent consent: config dir: %v\n", err)
		return "", false
	}
	return d, true
}

// runAgentConsent implements `tokenomics agent consent <grant|revoke|show> [scope]
// [--dir D]` — the device-side CONSENT verb that manages the local consents.json
// the collector consults before every report (CONSENT-001/003). grant/revoke edit
// exactly one scope; show prints the current granted set. Opt-in scopes default
// OFF; only inventory is granted until the dev grants more.
func runAgentConsent(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics agent consent", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "device state dir holding consents.json (default: <config>/agent)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `tokenomics agent consent — manage this device's local consent state

Usage:
  tokenomics agent consent show
  tokenomics agent consent grant  <scope>
  tokenomics agent consent revoke <scope>

Scopes: inventory, economics, usage, skills.list, skills.content
Opt-in scopes (economics/usage/skills.*) default OFF; inventory is enroll-implied.`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()
	if len(rest) == 0 {
		fs.Usage()
		return 2
	}
	action := rest[0]

	outDir, ok := agentConsentDir(*dir, stderr)
	if !ok {
		return 1
	}
	local, err := consent.Load(outDir)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent consent: %v\n", err)
		return 1
	}

	switch action {
	case "show":
		b, _ := json.Marshal(map[string]any{
			"granted": local.SortedGranted(),
			"scopes":  local.Grants,
		})
		fmt.Fprintln(stdout, string(b))
		return 0
	case "grant", "revoke":
		if len(rest) < 2 {
			fmt.Fprintf(stderr, "tokenomics agent consent %s: a scope is required\n", action)
			return 2
		}
		scope := rest[1]
		var opErr error
		if action == "grant" {
			opErr = local.Grant(scope)
		} else {
			opErr = local.Revoke(scope)
		}
		if opErr != nil {
			fmt.Fprintf(stderr, "tokenomics agent consent: %v\n", opErr)
			return 2
		}
		if err := local.Save(outDir, agentNow()); err != nil {
			fmt.Fprintf(stderr, "tokenomics agent consent: persist: %v\n", err)
			return 1
		}
		past := "granted"
		if action == "revoke" {
			past = "revoked"
		}
		fmt.Fprintf(stdout, "%s: %s\n", past, scope)
		return 0
	default:
		fmt.Fprintf(stderr, "tokenomics agent consent: unknown action %q (grant, revoke, show)\n", action)
		return 2
	}
}

// runAgentReport implements `tokenomics agent report [--dir D] [--fields-file F]`
// — the device-side collector. It reads consents.json FIRST, gathers the candidate
// report fields (from --fields-file for deterministic runs, otherwise assembled
// live), passes them through the consent chokepoint so ONLY granted-scope
// allowlisted fields survive, and prints the outbound wire payload to stdout — the
// captured report a device would send. An ungranted scope's data is never placed
// on the wire (CONSENT-001).
func runAgentReport(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics agent report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "device state dir holding consents.json (default: <config>/agent)")
	fieldsFile := fs.String("fields-file", "", "JSON map of candidate report fields (deterministic seam; default: assemble live)")
	fs.Usage = func() {
		fmt.Fprintln(stderr, `tokenomics agent report — build the consent-filtered outbound report (dry-run)

Reads consents.json FIRST, then collects candidate fields and emits ONLY the
allowlisted fields whose scope this device grants. Nothing outside the granted
scopes ever reaches the wire (CONSENT-001).`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}

	outDir, ok := agentConsentDir(*dir, stderr)
	if !ok {
		return 1
	}

	// Consult consents.json BEFORE collecting anything.
	local, err := consent.Load(outDir)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent report: %v\n", err)
		return 1
	}

	candidate, err := collectCandidateFields(*fieldsFile, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent report: %v\n", err)
		return 1
	}

	// The agent-side chokepoint: keep only allowlisted fields whose scope is granted.
	fields := local.Collect(candidate)

	payload := map[string]any{
		"consents_consulted": local.SortedGranted(),
		"report": map[string]any{
			"schema_version": "cr2",
		},
		"fields": fields,
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics agent report: marshal: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(b))
	return 0
}

// collectCandidateFields returns the full set of candidate report fields BEFORE
// the consent filter. With --fields-file it reads a JSON map (the deterministic
// seam tests use); otherwise it assembles a live snapshot and maps a
// representative subset of the wire allowlist across scopes. The consent chokepoint
// (not this collector) decides what actually crosses the wire.
func collectCandidateFields(fieldsFile string, stderr *os.File) (map[string]any, error) {
	if fieldsFile != "" {
		b, err := os.ReadFile(fieldsFile)
		if err != nil {
			return nil, fmt.Errorf("read fields-file: %w", err)
		}
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			return nil, fmt.Errorf("parse fields-file: %w", err)
		}
		return m, nil
	}

	// Live path: inventory is always available from the runtime; economics/usage
	// come from the assembled snapshot when it succeeds.
	cand := map[string]any{
		"inventory.system.os":           runtime.GOOS,
		"inventory.system.arch":         runtime.GOARCH,
		"inventory.system.tool_version": version,
		"inventory.system.go_version":   runtime.Version(),
	}
	if snap, _, ok := assembleSnapshot("", stderr); ok {
		if snap.System.Hostname != "" {
			cand["inventory.hostname"] = snap.System.Hostname
		}
		cand["economics.rating.score"] = snap.Rating.Score
		cand["economics.rating.grade"] = snap.Rating.Grade
		cand["economics.rating.tokenomics_multiplier"] = snap.Rating.TokenomicsMultiplier
		t := snap.Windows.Total.Tokens
		cand["usage.records.total"] = t.InputTokens + t.OutputTokens
		// The trailing per-day usage series (usage-scoped): the engine genuinely
		// carries per-day grain (snapshot.DailySeries), so it is emitted honestly —
		// never synthesized. The consent chokepoint gates it under `usage`; a device
		// without that grant drops it (CONSENT-001).
		if len(snap.DailySeries) > 0 {
			cand["usage.daily_series"] = snap.DailySeries
		}
	}
	return cand, nil
}
