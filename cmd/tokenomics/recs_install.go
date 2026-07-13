package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/install"
)

// runRecsInstall is the headless per-rec install surface (endgame P2a). Today it
// is DRY-RUN ONLY: it prints the typed plan a rec's install spec produces — the
// ordered steps, their declared filesystem effects, the harness paths execution
// WOULD touch, and the activation signatures that would prove it worked — and it
// writes nothing, anywhere.
//
//	tokenomics recs install <id> [--dry-run] [--json]
//
// `--execute` is REFUSED (exit 2). Installing a rec ultimately writes into
// harness dirs (~/.claude/skills, mcpServers), which CLAUDE.md hard rule 2
// declares READ-ONLY. The consent-gated execute mechanism (explicit flag +
// persisted per-plan-hash consent + per-file diff preview + backup/rollback) is
// designed but NOT built: it is an owner decision, written up in
// .deify/endgame-mission/P2A-INSTALL-ENGINE.md §4.
//
// Exit: 0 plan printed · 2 usage / unknown rec / --execute refused.
func runRecsInstall(args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("recs install", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var (
		dryRun  = fs.Bool("dry-run", true, "plan only; never execute (the only supported mode)")
		execute = fs.Bool("execute", false, "REFUSED: no execute path exists in this build")
		asJSON  = fs.Bool("json", false, "print the plan as JSON")
	)
	fs.Usage = func() {
		fmt.Fprintf(stderr, "usage: tokenomics recs install <rec-id> [--dry-run] [--json]\n\n")
		fmt.Fprintf(stderr, "  Prints the dry-run install plan for a recommendation. Writes nothing.\n")
		fmt.Fprintf(stderr, "  recs with an authored install spec: %s\n\n", strings.Join(install.SpecIDs(), ", "))
		fs.PrintDefaults()
	}
	// The rec id may come before or after the flags (`recs install semble --json`
	// reads naturally, but Go's flag package stops at the first positional), so
	// lift a leading non-flag argument out before parsing.
	var recID string
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		recID, args = args[0], args[1:]
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	rest := fs.Args()
	if recID == "" && len(rest) == 1 {
		recID, rest = rest[0], nil
	}
	if recID == "" || len(rest) != 0 {
		fs.Usage()
		return 2
	}

	if *execute {
		fmt.Fprintln(stderr, "recs install: --execute is refused: this build has NO execute path.")
		fmt.Fprintln(stderr, "  Executing an install writes into harness dirs (~/.claude/…), which hard rule 2 forbids.")
		fmt.Fprintln(stderr, "  The consent-gated mechanism (explicit consent per plan hash, per-file diff preview,")
		fmt.Fprintln(stderr, "  backup + rollback) is designed in .deify/endgame-mission/P2A-INSTALL-ENGINE.md §4 and")
		fmt.Fprintln(stderr, "  awaits the owner's decision. Use --dry-run.")
		return 2
	}
	if !*dryRun {
		fmt.Fprintln(stderr, "recs install: --dry-run=false is not supported (no execute path exists).")
		return 2
	}

	plan, err := install.PlanFor(recID)
	if err != nil {
		fmt.Fprintf(stderr, "recs install: %v\n", err)
		return 2
	}

	if *asJSON {
		b, err := plan.JSON()
		if err != nil {
			fmt.Fprintf(stderr, "recs install: encode plan: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(b))
		return 0
	}

	printPlan(stdout, plan)
	return 0
}

// printPlan renders the human view of a dry-run plan: what would run, what it
// would touch, and how activation would be proven. It prints no host-absolute
// paths and no secrets — the plan carries only home-relative display paths.
func printPlan(stdout *os.File, p install.Plan) {
	fmt.Fprintf(stdout, "install plan · %s (harness: %s) · DRY RUN — nothing is executed\n", p.RecID, p.Harness)
	fmt.Fprintf(stdout, "%s\n", p.Summary)
	fmt.Fprintf(stdout, "provenance: %s · plan hash: %s\n\n", p.Provenance, p.PlanHash[:12])

	if len(p.Requires) > 0 {
		fmt.Fprintln(stdout, "requires:")
		for _, r := range p.Requires {
			fmt.Fprintf(stdout, "  - %s (%s)\n", r.Binary, r.Why)
		}
		fmt.Fprintln(stdout)
	}

	fmt.Fprintln(stdout, "steps:")
	for _, st := range p.Steps {
		fmt.Fprintf(stdout, "  %d. [%s] %s (checkpoint %s, %ds", st.Index, st.Kind, st.Description, st.CheckpointID, st.TimeoutSeconds)
		if !st.Idempotent {
			fmt.Fprint(stdout, ", NOT idempotent")
		}
		fmt.Fprintln(stdout, ")")
		fmt.Fprintf(stdout, "     $ %s\n", st.Command)
		for _, e := range st.Effects {
			fmt.Fprintf(stdout, "     → %s %s [%s]\n", e.Op, e.Path, e.Scope)
		}
	}

	fmt.Fprintln(stdout, "\nactivation check (the detector's own signatures):")
	for _, sig := range p.Activation {
		fmt.Fprintf(stdout, "  - %s: %s\n", sig.Kind, sig.Param)
	}

	// Report whether the rec is ALREADY active on this machine — a read-only
	// probe through the same detection sources the rest of the product uses.
	if spec, ok := install.SpecFor(p.RecID); ok {
		checker := install.DetectChecker{Sources: detect.DefaultSources()}
		if active, matched := checker.Active(spec); active {
			fmt.Fprintf(stdout, "  status: ALREADY ACTIVE on this machine (matched by %s)\n", matched)
		} else {
			fmt.Fprintln(stdout, "  status: not detected on this machine")
		}
	}

	if len(p.HarnessWrites) > 0 {
		fmt.Fprintf(stdout, "\nharness writes (%d) — consent-gated, NOT performed:\n", len(p.HarnessWrites))
		for _, e := range p.HarnessWrites {
			fmt.Fprintf(stdout, "  ! %s %s\n", e.Op, e.Path)
		}
	}

	fmt.Fprintln(stdout, "\nwarnings:")
	for _, w := range p.Warnings {
		fmt.Fprintf(stdout, "  * %s\n", w)
	}
}
