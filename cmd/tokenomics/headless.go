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
	"encoding/json"
	"flag"
	"fmt"
	"os"

	"tokenomics/internal/core/applyplan"
	"tokenomics/internal/core/config"
	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/engine"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/wire"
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
	case "apply":
		return runApply(args[1:], stdout, stderr), true
	case "config":
		return runConfig(args[1:], stdout, stderr), true
	case "recs":
		return runRecs(args[1:], stdout, stderr), true
	case "profile":
		return runProfile(args[1:], stdout, stderr), true
	case "desired":
		return dispatchDesired(args[1:], stdout, stderr), true
	case "msg":
		return runMsg(args[1:], stdout, stderr), true
	case "update":
		return runUpdate(args[1:], stdout, stderr), true
	case "agent":
		// Handled by dispatchAgent (the device-side client) after this pass.
		return 0, false
	default:
		fmt.Fprintf(stderr, "tokenomics: unknown command %q\n\ntry one of:\n  tokenomics report --json\n  tokenomics policy --policy %s\n  tokenomics apply [--policy P] [--from-cache] [--dry-run] [--json]\n  tokenomics msg inbox --json\n  tokenomics msg suggest --rec ID\n  tokenomics --help\n", args[0], policy.PolicyFileName)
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
		// Honor the deterministic-clock seam so headless snapshots are byte-stable
		// under a pinned TOKENOMICS_NOW (VAL-HEADLESS-005). Zero → engine falls back
		// to the wall clock (normal operation).
		Now: envNow(),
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
	// `policy lint` is a distinct subcommand (schema validation, exit 0/3),
	// routed before flag parsing so its own flag set owns the remaining args.
	if len(args) > 0 && args[0] == "lint" {
		return runPolicyLint(args[1:], stdout, stderr)
	}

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
	report := policy.BuildCentralReport(pol, resolved, snap, headlessNow())
	data, err := report.JSON()
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: encode: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, string(data))
	return 0
}

// runPolicyLint implements `tokenomics policy lint` (VAL-POLICY-009): schema-lint
// the desired-tool policy against the recommendation catalog and exit by the
// schema-validity verdict — 0 for a schema-valid policy, 3 for a schema-invalid
// one. Warnings are surfaced on stderr but do not fail the lint. An unresolvable,
// unreadable, or malformed policy is itself a schema-resolution failure → exit 3
// (DESIGN §6, the new-command ladder; contrast `policy`, which stays exit 1).
func runPolicyLint(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics policy lint", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		policyPath string
		provider   string
	)
	fs.StringVar(&policyPath, "policy", "", "path to the desired-tool policy ("+policy.PolicyFileName+"); default: ./"+policy.PolicyFileName+" then ~/.config/tokenomics/"+policy.PolicyFileName)
	fs.StringVar(&provider, "provider", "native", "usage data provider used to resolve the catalog: native (default) or ccusage")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics policy lint — schema-lint the desired-tool policy (headless)

Usage:
  tokenomics policy lint [--policy PATH] [--provider native|ccusage]

Validates %s against the recommendation catalog: known schema version, non-empty
and unique tool ids, ids that resolve against the catalog, valid states, no
required/forbidden collision, compiling sensitivity globs, and more. Exits 0 for
a schema-valid policy and 3 for a schema-invalid one; warnings print to stderr.
`, policy.PolicyFileName)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}

	// On this NEW command an unresolvable/unreadable/invalid policy is a
	// schema-resolution failure → exit 3 (not the shipped `policy` exit 1).
	resolved, err := policy.Resolve(policyPath)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 3
	}
	pol, err := policy.Load(resolved)
	if err != nil {
		fmt.Fprintf(stderr, "tokenomics: %v\n", err)
		return 3
	}

	// Resolve the catalog ids the policy's tool ids are linted against.
	snap, code, ok := assembleSnapshot(provider, stderr)
	if !ok {
		return code
	}
	catalogIDs := make([]string, 0, len(snap.Catalog))
	for _, e := range snap.Catalog {
		catalogIDs = append(catalogIDs, e.ID)
	}

	diags := policy.Lint(pol, catalogIDs)
	for _, d := range diags {
		where := ""
		if d.ToolID != "" {
			where = " [" + d.ToolID + "]"
		}
		fmt.Fprintf(stderr, "%s: %s%s: %s\n", d.Severity, d.Code, where, d.Message)
	}
	if policy.HasError(diags) {
		fmt.Fprintf(stderr, "tokenomics: policy %s is schema-invalid\n", resolved)
		return 3
	}
	fmt.Fprintf(stdout, "policy %s is schema-valid\n", resolved)
	return 0
}

// Apply-path injection seams. These default to the real production behavior and
// are overridden ONLY by the apply tests so every VAL-APPLY exit-code contract
// can be proven deterministically (AGENTS.md "Testable seams required") without
// depending on the live machine's detected tools, git remote, or auth mode:
//
//   - applyAssemble   → the snapshot the diff is computed against (catalog
//     presence). Tests inject a hand-built snapshot so converged / drift /
//     forbidden-present are deterministic regardless of what is on PATH.
//   - applySources    → the detect.Sources the sensitivity classifier probes
//     (git remotes + auth mode). Tests inject a stub returning a non-whitelisted
//     remote and a personal auth mode to exercise the exit-6 path, or a Run that
//     records invocations to prove the git probe never fires (VAL-APPLY-016).
//   - applyExecutor   → the Phase-1 executor factory. The default returns the
//     honest NoopExecutor for any failFast value (nothing mutates, so fail-fast
//     is a no-op today); tests inject an executor that emits PendingRestart /
//     Failed outcomes and honors failFast to prove VAL-APPLY-012/013.
//
// The production defaults are the same DefaultExecutor()/DefaultSources()/
// assembleSnapshot the command shipped with — the seams add a test hook, never a
// behavior change on the real path.
var (
	applyAssemble = assembleSnapshot
	applyExecutor = func(failFast bool) applyplan.Executor {
		_ = failFast // Phase-1 NoopExecutor never fails, so fail-fast is a no-op.
		return applyplan.DefaultExecutor()
	}
	applySources = detect.DefaultSources
)

// applyReportHook, when armed, receives the canonical JSON of the reconcile
// report runApply just built (the cr2 CentralReport whose .Reconcile brief the
// server's report.go ingests). The resident `agent run` loop arms it around a
// from-cache apply so a converged tick can push the SAME report to the control
// plane (VAL-AGENT-RUN-001 auto reconcile report); nil for every one-shot verb.
// Set/cleared only from the single-threaded loop — not concurrency-safe.
var applyReportHook func(reportJSON []byte)

// applyExitPrecedence ranks the apply exit codes (VAL-APPLY-008/009, RES-12):
// when several outcomes occur, the highest-ranked code wins. Ordering high→low
// is 2 > 1 > 3 > 6 > 4 > 5 > 0. It is the SINGLE source used by runApply's
// upgradeExit and is frozen field-for-field by the exitcodes golden
// (VAL-GOLDEN-008) so the ladder can never be silently reordered.
var applyExitPrecedence = map[int]int{0: 0, 1: 5, 2: 6, 3: 4, 4: 2, 5: 1, 6: 3}

// applyExitMeanings is the frozen, append-only meaning of each apply exit code.
// Codes 0/1/2 are the current CLI convention; 3/4/5/6 are the reserved headless
// apply ladder (4=drift, 5=converged-from-cache — NOT the stale
// 4=converged-from-cache reading). The exitcodes golden pins these so a code can
// never be renamed or reused (VAL-GOLDEN-008 / ADR-Q11).
var applyExitMeanings = map[int]string{
	0: "converged",
	1: "internal error (I/O, config, assembly)",
	2: "usage error (bad/contradictory flags)",
	3: "policy resolution failure (missing, unreadable, malformed, invalid schema)",
	4: "residual drift (desired != detected)",
	5: "converged from cache (advisory non-zero, offline)",
	6: "sensitivity violation (sensitive work on disallowed auth)",
}

// runApply implements `tokenomics apply` (VAL-APPLY-001..016): reconcile the
// machine to a desired tool policy. It computes the diff (Plan), optionally
// executes it (NoopExecutor by default, Phase-1), and reports the result with
// one of 7 exit codes:
//
// 0: fully converged
// 1: internal error (I/O, config, assembly)
// 2: usage error (bad flags, contradictory flags)
// 3: policy resolution failure (missing, unreadable, malformed, invalid schema)
// 4: residual drift (desired != detected)
// 5: converged from cache (advisory non-zero)
// 6: sensitivity violation (sensitive work on disallowed auth)
//
// Exit precedence (highest to lowest): 2 > 1 > 3 > 6 > 4 > 5 > 0.
func runApply(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("tokenomics apply", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		asJSON           bool
		policyPath       string
		fromCache        bool
		dryRun           bool
		pendingRestartOK bool
		failFast         bool
		execute          bool
		provider         string
	)
	fs.BoolVar(&asJSON, "json", false, "emit the plan and report as JSON (default: human-readable diff)")
	fs.StringVar(&policyPath, "policy", "", "path to the desired-tool policy; incompatible with --from-cache")
	fs.BoolVar(&fromCache, "from-cache", false, "use the agent-cached desired.json instead of --policy; incompatible with --policy")
	fs.BoolVar(&dryRun, "dry-run", false, "compute and emit the plan without executing")
	fs.BoolVar(&pendingRestartOK, "pending-restart-ok", false, "treat a pending_restart outcome as compliant (exit 0 if the only issue)")
	fs.BoolVar(&failFast, "fail-fast", false, "abort the batch on the first failing step (default: continue-on-error)")
	fs.BoolVar(&execute, "execute", false, "run hash-pinned per-tool setup scripts (real mutation; default: report-only NoopExecutor); incompatible with --dry-run")
	fs.StringVar(&provider, "provider", "native", "usage data provider: native (default) or ccusage")
	fs.Usage = func() {
		fmt.Fprintf(stderr, `tokenomics apply — reconcile the machine to a desired tool policy (headless)

Usage:
  tokenomics apply [--policy PATH] [--dry-run] [--json] [--pending-restart-ok]
  tokenomics apply --from-cache [--dry-run] [--json] [--pending-restart-ok]
  tokenomics apply --policy PATH --execute [--fail-fast] [--json]

Computes the desired-vs-detected diff. Setup scripts run only under --execute
(real mutation, hash-pinned to each tool's policy pin); the default is report-only
(nothing is mutated). --dry-run and --execute are mutually exclusive. Reports the
result with an exit code
reflecting the outcome: 0 converged, 1 internal error, 2 usage error, 3 policy
failure, 4 drift, 5 converged-from-cache (advisory), 6 sensitivity violation.
Safe in a pipe / non-TTY; never prompts.
`)
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}

	// VAL-APPLY-007: --policy and --from-cache are mutually exclusive.
	if policyPath != "" && fromCache {
		fmt.Fprintf(stderr, "tokenomics: --policy and --from-cache are mutually exclusive\n")
		return 2
	}

	// GAP-001: --dry-run computes without executing; --execute mutates. Asking for
	// both is contradictory — fail usage-closed (exit 2) rather than silently letting
	// dry-run win, mirroring the --policy/--from-cache mutual-exclusion convention.
	if dryRun && execute {
		fmt.Fprintf(stderr, "tokenomics: --dry-run and --execute are mutually exclusive\n")
		return 2
	}

	// Exitcode tracker: the final exit code is the highest-precedence one.
	// Start by assuming success; errors will upgrade it.
	exitCode := 0
	upgradeLocked := false

	upgradeExit := func(newCode int) {
		if upgradeLocked {
			return
		}
		// Precedence: 2 > 1 > 3 > 6 > 4 > 5 > 0 (applyExitPrecedence is the single
		// source of truth, frozen by the VAL-GOLDEN-008 exitcodes golden).
		if applyExitPrecedence[newCode] > applyExitPrecedence[exitCode] {
			exitCode = newCode
		}
	}

	// Load or resolve the policy.
	var pol policy.Policy
	var policySource string

	if fromCache {
		// VAL-APPLY-014: --from-cache consumes the agent-cached desired.json without
		// re-verifying the signature (the verify step is an upstream agent seam).
		// The path is the SINGLE shared cache location `agent sync` writes to
		// (enterpriseDesiredCachePath, B1) — XDG-aware via safeio, so sync's writer
		// and apply's reader can never diverge.
		desiredPath, perr := enterpriseDesiredCachePath()
		switch {
		case perr != nil:
			fmt.Fprintf(stderr, "tokenomics: --from-cache: resolve cache path: %v\n", perr)
			upgradeExit(3)
			pol = policy.Policy{Version: 2}
			policySource = ""
		default:
			desiredBytes, rerr := os.ReadFile(desiredPath)
			if rerr != nil {
				fmt.Fprintf(stderr, "tokenomics: --from-cache: failed to read %s: %v\n", desiredPath, rerr)
				upgradeExit(3)
				pol = policy.Policy{Version: 2}
				policySource = ""
			} else {
				var ds wire.DesiredState
				if err := json.Unmarshal(desiredBytes, &ds); err != nil {
					fmt.Fprintf(stderr, "tokenomics: --from-cache: failed to parse %s: %v\n", desiredPath, err)
					upgradeExit(3)
					pol = policy.Policy{Version: 2}
					policySource = ""
				} else {
					// Convert wire.Policy to policy.Policy.
					pol = wireToPolicy(ds.Policy)
					// Add sensitivity if present.
					if ds.Sensitivity.DefaultSensitive || len(ds.Sensitivity.NonSensitiveRepos) > 0 || len(ds.Sensitivity.RequiredAuthForSensitive) > 0 {
						pol.Sensitivity = &policy.SensitivityPolicy{
							DefaultSensitive:         ds.Sensitivity.DefaultSensitive,
							NonSensitiveRepos:        ds.Sensitivity.NonSensitiveRepos,
							RequiredAuthForSensitive: ds.Sensitivity.RequiredAuthForSensitive,
						}
					}
					policySource = desiredPath
				}
			}
		}
	} else {
		// Resolve and load the policy file.
		resolved, err := policy.Resolve(policyPath)
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics: %v\n", err)
			upgradeExit(3)
			// Continue with minimal policy for reporting.
			pol = policy.Policy{Version: 2}
			policySource = ""
		} else {
			var err2 error
			pol, err2 = policy.Load(resolved)
			if err2 != nil {
				fmt.Fprintf(stderr, "tokenomics: %v\n", err2)
				upgradeExit(3)
				pol = policy.Policy{Version: 2}
				policySource = ""
			} else {
				// Lint the policy before proceeding.
				snap, code, ok := applyAssemble(provider, stderr)
				if !ok {
					upgradeExit(code)
					policySource = resolved
					pol = policy.Policy{Version: 2}
				} else {
					catalogIDs := make([]string, 0, len(snap.Catalog))
					for _, e := range snap.Catalog {
						catalogIDs = append(catalogIDs, e.ID)
					}
					diags := policy.Lint(pol, catalogIDs)
					if policy.HasError(diags) {
						fmt.Fprintf(stderr, "tokenomics: policy %s is schema-invalid\n", resolved)
						upgradeExit(3)
					}
					policySource = resolved
				}
			}
		}
	}

	// Early return if policy failed and we're not in --from-cache mode.
	if !fromCache && exitCode == 3 {
		return exitCode
	}

	// Lock exit code once we've moved past policy/usage validation.
	// (Further errors won't upgrade past 1, 4, 5, 6)
	if exitCode == 2 || exitCode == 3 {
		upgradeLocked = true
	}

	// Assemble the snapshot.
	snap, code, ok := applyAssemble(provider, stderr)
	if !ok {
		upgradeExit(code)
		// Continue with an empty snapshot for reporting.
		snap = snapshot.Snapshot{}
	}

	// Compute the diff. Stamp from the pinned clock seam when set so apply --json
	// is byte-stable across repeated runs on the same inputs (VAL-HEADLESS-005).
	now := headlessNow()
	plan := applyplan.Plan(pol, snap, now)

	// Check for sensitivity violations if the policy has a sensitivity block.
	var violations []policy.Violation
	if pol.Sensitivity != nil {
		// Get the git remotes via the detect.Sources (injectable seam).
		sources := applySources()
		remotes, err := detect.GitRemotes(context.Background(), sources)
		if err != nil {
			// Fail-closed: if we can't detect remotes, treat as sensitive.
			remotes = []string{}
		}
		isSensitive := pol.Sensitivity.Classify(remotes)
		if isSensitive {
			// Sensitive work must run on an allowed auth mode on EVERY authenticated
			// harness — not just Claude. Checking only authResults[0] left a fail-OPEN
			// escape hatch: sensitive work through Codex on a personal ChatGPT OAuth
			// login went unflagged while Claude sat on an allowed mode. Flag a
			// violation for ANY detected harness whose (known) auth mode is outside
			// RequiredAuthForSensitive; harnesses with an "unknown" mode are not
			// authenticated and carry no risk, so they are skipped.
			authAllowed := func(mode string) bool {
				for _, allowed := range pol.Sensitivity.RequiredAuthForSensitive {
					if allowed == mode {
						return true
					}
				}
				return false
			}
			for _, ar := range detect.Auth(sources) {
				if ar.Mode == "" || ar.Mode == detect.AuthUnknown {
					continue // not authenticated on this harness → no sensitive-work risk
				}
				if !authAllowed(ar.Mode) {
					violations = append(violations, policy.Violation{
						Kind:   "sensitive-work-on-personal-auth",
						Detail: fmt.Sprintf("sensitive repository detected on disallowed auth mode %q for %s", ar.Mode, ar.Harness),
					})
					upgradeExit(6)
				}
			}
		}
	}

	// If only doing a dry-run, emit the plan and return.
	if dryRun {
		if asJSON {
			// Emit the plan as JSON.
			planJSON := struct {
				Plan       applyplan.PlanResult `json:"plan"`
				Violations []policy.Violation   `json:"violations,omitempty"`
			}{
				Plan:       plan,
				Violations: violations,
			}
			data, err := json.Marshal(planJSON)
			if err != nil {
				fmt.Fprintf(stderr, "tokenomics: encode: %v\n", err)
				upgradeExit(1)
				return exitCode
			}
			fmt.Fprintln(stdout, string(data))
		} else {
			// Emit the plan as human-readable diff.
			for _, step := range plan.Steps {
				action := "="
				verb := "noop"
				switch step.Action {
				case applyplan.ActionEnsure:
					action, verb = "+", "ensure"
				case applyplan.ActionForbid:
					action, verb = "-", "forbid"
				}
				fmt.Fprintf(stdout, "%s %s %s\n", action, verb, step.RecID)
			}
		}
		// Return drift code if there are actionable steps or violations.
		if plan.Actionable > 0 || len(violations) > 0 {
			upgradeExit(4)
		}
		return exitCode
	}

	// Execute the plan. Default (report-only) goes through the applyExecutor factory
	// seam — the honest NoopExecutor in production, an injected fake in tests. The
	// factory receives --fail-fast so a real Phase-2 executor can abort the batch on
	// the first failing step; the NoopExecutor never fails, so today it is a no-op
	// (VAL-APPLY-013 is proven with an injected test executor).
	//
	// GAP-001: `--execute` is the explicit operator opt-in to REAL mutation — it
	// selects the hash-pinned scriptExecutor built from the resolved policy, bypassing
	// the (test-only) factory seam. Without it, behavior is byte-identical to before.
	var exec applyplan.Executor
	if execute {
		exec = newScriptExecutor(pol, failFast)
	} else {
		exec = applyExecutor(failFast)
	}
	res := exec.Apply(context.Background(), plan)

	// Compute the effective multipliers for the report.
	currentSet, desiredSet := applyplan.ActiveSets(pol, snap)
	effCurrent := engine.EffectiveMultiplier(snap.Catalog, currentSet, 0)
	effDesired := engine.EffectiveMultiplier(snap.Catalog, desiredSet, 0)

	// Build the report.
	rep := applyplan.BuildReconcileReport(pol, policySource, snap, plan, res, effCurrent, effDesired, fromCache, now)
	rep.Reconcile.Violations = violations

	// Determine the exit code based on the reconciliation result.
	if len(violations) > 0 {
		upgradeExit(6)
	}
	if !rep.Reconcile.Converged {
		upgradeExit(4)
	}
	if fromCache && rep.Reconcile.Converged && exitCode == 0 {
		upgradeExit(5)
	}

	// Handle --pending-restart-ok flag: when the ONLY thing keeping the machine
	// from converged is one-or-more pending_restart recs (every non-compliant rec
	// is pending a harness restart, and there are no other outstanding items),
	// treat that as compliant and exit 0. The report still records PendingRestart:
	// true on each such rec (VAL-APPLY-012) — only the exit code is downgraded.
	// Any real drift (a desired-absent or forbidden-present rec) leaves a
	// non-pending non-compliant rec, so the flag does NOT mask it (stays exit 4).
	if pendingRestartOK && exitCode == 4 {
		allPendingRestart := true
		for _, ro := range rep.Reconcile.PerRec {
			if !ro.Compliant && !ro.PendingRestart {
				allPendingRestart = false
				break
			}
		}
		if allPendingRestart {
			exitCode = 0
		}
	}

	// Hand the finished report (cr2 with .Reconcile) to the capture seam when one
	// is armed — the resident `agent run` loop's hook, so a converged apply's
	// reconcile report can be pushed to the control plane verbatim
	// (VAL-AGENT-RUN-001). Nil in every one-shot invocation.
	if applyReportHook != nil {
		if data, jerr := rep.JSON(); jerr == nil {
			applyReportHook(data)
		}
	}

	// Emit the result.
	if asJSON {
		// Emit as JSON.
		data, err := rep.JSON()
		if err != nil {
			fmt.Fprintf(stderr, "tokenomics: encode: %v\n", err)
			upgradeExit(1)
			return exitCode
		}
		fmt.Fprintln(stdout, string(data))
	} else {
		// Emit as human-readable diff and summary.
		for _, step := range plan.Steps {
			action := "="
			verb := "noop"
			switch step.Action {
			case applyplan.ActionEnsure:
				action, verb = "+", "ensure"
			case applyplan.ActionForbid:
				action, verb = "-", "forbid"
			}
			fmt.Fprintf(stdout, "%s %s %s\n", action, verb, step.RecID)
		}
		// Emit summary.
		fmt.Fprintf(stdout, "policy %s: %d of %d compliant\n", rep.Policy.Rev, rep.Summary.CompliantCount, rep.Summary.Total)
		if len(violations) > 0 {
			for _, v := range violations {
				fmt.Fprintf(stdout, "violation: %s: %s\n", v.Kind, v.Detail)
			}
		}
	}

	return exitCode
}
