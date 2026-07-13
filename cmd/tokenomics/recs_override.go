package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"tokenomics/internal/core/recoverride"
	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/tui"
)

// runRecsSet is the headless status-override control surface (Goal 3b: every TUI
// capability drivable from the CLI). It gives the user "complete control" of a
// recommendation's status from a script or agent, writing the SAME
// rec_overrides.json the interactive cycle key uses:
//
//	tokenomics recs set <id> <not-installed|available|active|auto>
//
// "auto" CLEARS the override, reverting the rec to its detected status — detection
// truth is never destroyed, so auto is always a clean revert. It is wired into the
// recs verb switch (see recs.go) via INTEGRATION.md.
func runRecsSet(args []string, stdout, stderr *os.File) int {
	if len(args) < 2 {
		fmt.Fprintln(stderr, "usage: tokenomics recs set <id> <not-installed|available|active|auto>")
		return 2
	}
	id, status := args[0], args[1]

	store, err := recoverride.Load()
	if err != nil {
		fmt.Fprintf(stderr, "recs set: load overrides: %v\n", err)
		return 1
	}

	if status == "auto" {
		if store.Clear(id) {
			if _, err := recoverride.Save(store); err != nil {
				fmt.Fprintf(stderr, "recs set: save: %v\n", err)
				return 1
			}
			fmt.Fprintf(stdout, "cleared override for %s (reverts to detected)\n", id)
		} else {
			fmt.Fprintf(stdout, "%s had no override (already detected)\n", id)
		}
		return 0
	}

	if !recoverride.ValidStatus(status) {
		fmt.Fprintf(stderr, "recs set: invalid status %q (want not-installed|available|active|auto)\n", status)
		return 2
	}
	if err := store.Set(id, status, time.Now()); err != nil {
		fmt.Fprintf(stderr, "recs set: %v\n", err)
		return 2
	}
	if _, err := recoverride.Save(store); err != nil {
		fmt.Fprintf(stderr, "recs set: save: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "set %s → %s (user override)\n", id, status)
	return 0
}

// runRecsStatus prints each rec's detected + effective status and origin, folding
// user overrides over detection through the same recoverride.Merge seam the TUI
// uses. With --json it emits the []recoverride.Effective array (id/detected/
// effective/origin/override) — the machine-readable provenance surface.
//
//	tokenomics recs status [--json] [--ledger] [--provider <name>]
//
// --ledger is the ADDITIVE P2c extension (see recs_ledger.go): each rec also carries
// its status-ledger classification — idea-only / installed-untested / active-tested —
// with the evidence behind it. Without the flag the output is byte-for-byte the
// original contract, so no existing consumer moves.
func runRecsStatus(args []string, stdout, stderr *os.File) int {
	asJSON := false
	withLedger := false
	provider := "native"
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			asJSON = true
		case "--ledger":
			withLedger = true
		case "--provider":
			if i+1 < len(args) {
				i++
				provider = args[i]
			}
		default:
			fmt.Fprintf(stderr, "recs status: unexpected argument %q\n", args[i])
			return 2
		}
	}

	snap, code, ok := assembleSnapshot(provider, stderr)
	if !ok {
		return code
	}
	store, err := recoverride.Load()
	if err != nil {
		fmt.Fprintf(stderr, "recs status: load overrides: %v\n", err)
		return 1
	}
	// Honor the persisted display order so status output matches `recs list`.
	ordered := tui.ApplyRecOrder(snap.Catalog, tui.LoadRecOrder())
	merged := recoverride.Merge(ordered, store)

	if withLedger {
		return recsLedger(merged, ordered, asJSON, stdout, stderr)
	}

	if asJSON {
		data, err := json.MarshalIndent(merged, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "recs status: encode: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	// Index the ordered snapshot so the text view can annotate each status line
	// with the rec's programmatic savings % + scope one-liner. The --json output
	// stays the pure recoverride.Effective provenance contract (status only).
	byID := make(map[string]snapshot.CatalogEntry, len(ordered))
	for _, e := range ordered {
		byID[e.ID] = e
	}
	for _, e := range merged {
		tag := ""
		if e.Origin == recoverride.OriginUser {
			tag = "  (user override; detected " + e.Detected + ")"
		}
		// An unprobed rec's "not-installed" is an UNPROVEN absence — say so rather than
		// let the line read as a measured fact (detect.UnprobeableReason).
		if e.Unprobeable {
			tag += "  (detection: UNKNOWN — no probe exists for this rec)"
		}
		econ := ""
		if ce, ok := byID[e.ID]; ok {
			econ = fmt.Sprintf("  %3d%%", ce.SavingsPercent())
			if sc := strings.TrimSpace(ce.Scope); sc != "" {
				econ += " · " + sc
			}
		}
		fmt.Fprintf(stdout, "%-22s %-14s%s%s\n", e.ID, e.Effective, econ, tag)
	}
	return 0
}
