package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"

	"tokenomics/internal/core/install"
	"tokenomics/internal/core/ledger"
	"tokenomics/internal/core/recoverride"
	"tokenomics/internal/core/snapshot"
)

// LedgerRow is the enriched `recs status --ledger --json` element: the EXISTING
// recoverride.Effective provenance contract, embedded unchanged, plus the P2c ledger
// classification. Embedding (not re-listing) is what makes the extension purely
// ADDITIVE — a consumer of the plain `recs status --json` array reads the same
// id/detected/effective/origin/override fields out of this one.
type LedgerRow struct {
	recoverride.Effective
	Ledger ledger.Row `json:"ledger"`
}

// planHashFingerprint is the ledger's staleness key, resolved to the SHARPEST evidence
// available per rec (agreed with LANE-P2A, 2026-07-13):
//
//	rec HAS an authored install spec → install.Plan.PlanHash — a hash of the actual step
//	  commands, declared effects and activation signatures. It excludes prose, so
//	  rewording a description never invalidates a real test result, while any change to
//	  what the install DOES always invalidates it. That is a strictly stronger staleness
//	  signal than the catalog definition, and stronger than an artifact version (which
//	  cannot even be known until execute lands).
//
//	rec has NO spec (17 of 20 today) → "" , so the ledger falls back to its own catalog
//	  fingerprint. ErrNoSpec is an expected state here, not an error to report: a rec
//	  nobody has written an installer for is a normal thing to hold an opinion about.
func planHashFingerprint(c snapshot.CatalogEntry) string {
	plan, err := install.PlanFor(c.ID)
	if err != nil {
		return "" // includes ErrNoSpec — fall back to the catalog fingerprint
	}
	return plan.PlanHash
}

// recsLedger renders the ledger view of `tokenomics recs status --ledger [--json]`:
// per-rec state (idea-only / installed-untested / active-tested), the evidence behind
// it, and a counts summary. It is read-only — classification derives from the live
// detection probes plus stored evidence, so nothing is written by looking.
func recsLedger(merged []recoverride.Effective, ordered []snapshot.CatalogEntry, asJSON bool, stdout, stderr *os.File) int {
	store, err := ledger.Load()
	if err != nil {
		fmt.Fprintf(stderr, "recs status: load ledger: %v\n", err)
		return 1
	}
	now := time.Now()
	if pinned := os.Getenv("TOKENOMICS_NOW"); pinned != "" {
		if t, perr := time.Parse(time.RFC3339, pinned); perr == nil {
			now = t
		}
	}
	rows := ledger.RowsWith(ordered, store, now, ledger.DefaultTTL, planHashFingerprint)
	byID := make(map[string]ledger.Row, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}

	if asJSON {
		out := make([]LedgerRow, 0, len(merged))
		for _, e := range merged {
			out = append(out, LedgerRow{Effective: e, Ledger: byID[e.ID]})
		}
		data, err := json.MarshalIndent(out, "", "  ")
		if err != nil {
			fmt.Fprintf(stderr, "recs status: encode: %v\n", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}

	// Pad the id column to the longest id in THIS listing so the state column stays a
	// true column (a rec id longer than a fixed width would otherwise shove it right).
	widest := 0
	for _, e := range merged {
		if n := len([]rune(e.ID)); n > widest {
			widest = n
		}
	}
	for _, e := range merged {
		r := byID[e.ID]
		mark := ""
		if r.Stale {
			mark = " (stale)"
		}
		fmt.Fprintf(stdout, "%-*s  %-18s%s  %s\n", widest, e.ID, r.State, mark, r.Reason)
	}
	c := ledger.Counts(rows)
	fmt.Fprintf(stdout, "\n%s\n", strings.TrimSpace(fmt.Sprintf("%d active-tested · %d installed-untested · %d idea-only · %d total",
		c[ledger.StateActiveTested], c[ledger.StateInstalledUntested], c[ledger.StateIdeaOnly], len(rows))))
	return 0
}
