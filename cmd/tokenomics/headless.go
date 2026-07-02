// Headless subcommands (the enterprise backbone, VAL-HEADLESS-001/002/003).
//
// These commands are non-interactive by construction: they never prompt, never
// launch the questionnaire or TUI, and are safe under a pipe or closed stdin
// (VAL-HEADLESS-003). Each returns exit 0 on success and a non-zero code on a
// real error (a bad flag → 2 from flag parsing; an unreadable config → 1). They
// print no secret values (AGENTS.md hard rule #6).
//
//	tokenomics report [--json] [--provider N]
//	    → the full Snapshot JSON on stdout (windows, per-model incl Codex,
//	      detection, rating, savings) — the same core value the TUI renders.
//	tokenomics policy [--json] [--policy PATH] [--provider N]
//	    → the central-report payload on stdout: per-tool desired/present/
//	      compliant status read from tokenomic_choices.yml, plus a summary,
//	      headline economics, and the deferred-upload stub.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"time"

	"tokenomics/internal/core/config"
	"tokenomics/internal/core/engine"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
)

// dispatchHeadless routes a headless subcommand. It returns (exitCode, true)
// when args begins with a recognized subcommand, and (0, false) when the caller
// should fall through to the default flag-based (TUI) behavior. An unrecognized
// first positional token is a usage error (exit 2).
func dispatchHeadless(args []string, stdout, stderr *os.File) (int, bool) {
	if len(args) == 0 {
		return 0, false
	}
	// A leading flag (e.g. "--json") is the classic flag-based invocation.
	if len(args[0]) > 0 && args[0][0] == '-' {
		return 0, false
	}
	switch args[0] {
	case "report":
		return runReport(args[1:], stdout, stderr), true
	case "policy":
		return runPolicy(args[1:], stdout, stderr), true
	default:
		fmt.Fprintf(stderr, "tokenomics: unknown command %q\n\ntry one of:\n  tokenomics report --json\n  tokenomics policy --policy %s\n  tokenomics --help\n", args[0], policy.PolicyFileName)
		return 2, true
	}
}

// assembleSnapshot loads the economics config and assembles the snapshot for a
// headless command. It centralizes the two shared error exits (config error /
// assembly error) so report and policy behave identically.
func assembleSnapshot(provider string, stderr *os.File) (snapshot.Snapshot, int, bool) {
	cfg, _, err := config.LoadOrDefault(config.UserConfigPath())
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: config error: %v\n", err)
		return snapshot.Snapshot{}, 1, false
	}
	snap, err := engine.Assemble(context.Background(), engine.Options{
		ToolVersion:    version,
		Config:         cfg,
		DataProviderID: provider,
	})
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return snapshot.Snapshot{}, 1, false
	}
	return snap, 0, true
}

// runReport implements `tokenomics report` (VAL-HEADLESS-001): emit the full
// Snapshot JSON to stdout. Report is inherently headless, so JSON is the only
// format; --json is accepted (and defaults on) for explicitness and symmetry
// with the classic `tokenomics --json`.
func runReport(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics report", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		asJSON   bool
		provider string
	)
	fs.BoolVar(&asJSON, "json", true, "emit the snapshot as JSON (default; the only report format)")
	fs.StringVar(&provider, "provider", "native", "usage data provider: native (default) or ccusage")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics report — emit the full snapshot as JSON (headless)

Usage:
  tokenomics report [--json] [--provider native|ccusage]

Emits the same structured snapshot the dashboard renders — usage windows,
per-model breakdown (including Codex), detection results, rating, and savings —
as JSON on stdout. Safe in a pipe / non-TTY; exits 0 on success.
`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_ = asJSON // report always emits JSON; the flag is accepted for symmetry.

	snap, code, ok := assembleSnapshot(provider, stderr)
	if !ok {
		return code
	}
	data, err := snap.JSON()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: encode: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}

// runPolicy implements `tokenomics policy` (VAL-HEADLESS-002): read the desired
// tool policy (tokenomic_choices.yml), compare it against detection-driven
// catalog presence, and emit the central-report payload. Reporting only — no
// install, enforcement, or upload happens (documented in the payload's Upload
// stub). A missing/unreadable/invalid policy exits non-zero (VAL-HEADLESS-003).
func runPolicy(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics policy", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		asJSON     bool
		policyPath string
		provider   string
	)
	fs.BoolVar(&asJSON, "json", true, "emit the central-report payload as JSON (default; the only format)")
	fs.StringVar(&policyPath, "policy", "", "path to the desired-tool policy ("+policy.PolicyFileName+"); default: ./"+policy.PolicyFileName+" then ~/.config/tokenomics/"+policy.PolicyFileName)
	fs.StringVar(&provider, "provider", "native", "usage data provider: native (default) or ccusage")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics policy — desired-vs-detected tool-policy compliance (headless)

Usage:
  tokenomics policy [--json] [--policy PATH] [--provider native|ccusage]

Reads an admin-declared desired tool policy (%s) and emits a central-report
payload on stdout: per-tool desired/present/compliant status, a summary,
headline economics, and a deferred-upload stub. REPORTING ONLY — tool install/
enforcement and real central upload are deferred to a later phase.

Safe in a pipe / non-TTY; exits 0 on success and non-zero on a missing or
unreadable/invalid policy file.
`, policy.PolicyFileName)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	_ = asJSON // policy always emits JSON; the flag is accepted for symmetry.

	resolved, err := policy.Resolve(policyPath)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 1
	}
	pol, err := policy.Load(resolved)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 1
	}

	snap, code, ok := assembleSnapshot(provider, stderr)
	if !ok {
		return code
	}
	report := policy.BuildCentralReport(pol, resolved, snap, time.Now())
	data, err := report.JSON()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: encode: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}
