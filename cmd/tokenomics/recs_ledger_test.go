package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/ledger"
	"tokenomics/internal/core/recoverride"
)

// TestRecsStatusLedger_JSONIsAdditive is the contract test for the P2c extension:
// `recs status --ledger --json` must carry EVERY field of the original
// []recoverride.Effective element (id/detected/effective/origin) unchanged, plus a
// new "ledger" object. Existing consumers of the plain surface therefore keep working
// on the enriched one.
func TestRecsStatusLedger_JSONIsAdditive(t *testing.T) {
	hermeticHome(t)

	code, plain, errOut := captureRun(t, "recs", "status", "--json")
	if code != 0 {
		t.Fatalf("recs status --json exit=%d stderr=%s", code, errOut)
	}
	var base []recoverride.Effective
	if err := json.Unmarshal([]byte(plain), &base); err != nil {
		t.Fatalf("plain status json: %v", err)
	}
	if len(base) == 0 {
		t.Fatal("empty catalog — cannot prove additivity")
	}

	code, enriched, errOut := captureRun(t, "recs", "status", "--ledger", "--json")
	if code != 0 {
		t.Fatalf("recs status --ledger --json exit=%d stderr=%s", code, errOut)
	}
	var rows []LedgerRow
	if err := json.Unmarshal([]byte(enriched), &rows); err != nil {
		t.Fatalf("ledger status json: %v", err)
	}
	if len(rows) != len(base) {
		t.Fatalf("ledger rows = %d, want %d (one per rec, same order)", len(rows), len(base))
	}
	for i, r := range rows {
		if r.Effective != base[i] {
			t.Fatalf("row %d: provenance contract changed:\n got %+v\nwant %+v", i, r.Effective, base[i])
		}
		switch r.Ledger.State {
		case ledger.StateIdeaOnly, ledger.StateInstalledUntested, ledger.StateActiveTested:
		default:
			t.Fatalf("row %d (%s): unknown ledger state %q", i, r.ID, r.Ledger.State)
		}
		if r.Ledger.Reason == "" {
			t.Fatalf("row %d (%s): ledger row must carry an honest reason", i, r.ID)
		}
	}
}

// TestRecsStatusLedger_EvidencePromotes drives the real CLI against a seeded ledger:
// with an OK install receipt + a fresh passing verification, the rec reports
// active-tested; with the receipt alone it reports installed-untested. Nothing but
// evidence moves a rec.
func TestRecsStatusLedger_EvidencePromotes(t *testing.T) {
	hermeticHome(t)
	const id = "semble"
	now := time.Now()

	// Receipt only → installed-untested (installed, but nothing proved it works).
	var s ledger.Store
	if err := s.RecordInstall(ledger.Receipt{RecID: id, Method: "install-engine", OK: true}, now); err != nil {
		t.Fatalf("RecordInstall: %v", err)
	}
	if _, err := ledger.Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := ledgerStateOf(t, id); got != ledger.StateInstalledUntested {
		t.Fatalf("with receipt only: state = %q, want %s", got, ledger.StateInstalledUntested)
	}

	// + a fresh passing sandbox verification → active-tested.
	// The fingerprint is read back from the live catalog so it matches by construction.
	if err := s.RecordVerification(id, ledger.Verification{
		Result: ledger.ResultPass, Source: "sandbox", Fingerprint: liveFingerprint(t, id),
	}, now); err != nil {
		t.Fatalf("RecordVerification: %v", err)
	}
	if _, err := ledger.Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := ledgerStateOf(t, id); got != ledger.StateActiveTested {
		t.Fatalf("with receipt + fresh pass: state = %q, want %s", got, ledger.StateActiveTested)
	}

	// A verification taken against a DIFFERENT rec definition goes stale → demoted.
	if err := s.RecordVerification(id, ledger.Verification{
		Result: ledger.ResultPass, Source: "sandbox", Fingerprint: "fingerprint-of-an-older-rec",
	}, now); err != nil {
		t.Fatalf("RecordVerification: %v", err)
	}
	if _, err := ledger.Save(s); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if got := ledgerStateOf(t, id); got != ledger.StateInstalledUntested {
		t.Fatalf("with a stale pass: state = %q, want %s (demoted)", got, ledger.StateInstalledUntested)
	}

	// The text surface stays honest too.
	code, out, errOut := captureRun(t, "recs", "status", "--ledger")
	if code != 0 {
		t.Fatalf("recs status --ledger exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, "(stale)") || !strings.Contains(out, "idea-only") {
		t.Fatalf("text ledger view should show the stale mark and the idea-only recs, got:\n%s", out)
	}
}

// ledgerStateOf runs the real CLI and returns id's reported ledger state.
func ledgerStateOf(t *testing.T, id string) string {
	t.Helper()
	code, out, errOut := captureRun(t, "recs", "status", "--ledger", "--json")
	if code != 0 {
		t.Fatalf("recs status --ledger --json exit=%d stderr=%s", code, errOut)
	}
	var rows []LedgerRow
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("decode: %v", err)
	}
	for _, r := range rows {
		if r.ID == id {
			return r.Ledger.State
		}
	}
	t.Fatalf("rec %q not in ledger output", id)
	return ""
}

// liveFingerprint resolves the rec's staleness key through the CLI's OWN resolver
// (planHashFingerprint: PlanHash where a spec exists, catalog fingerprint otherwise),
// falling back exactly as the read path does.
//
// This is not a test convenience — it is the contract. A verification must be RECORDED
// under the same fingerprint scheme it is later CLASSIFIED under, or the two keys live
// in different namespaces, never match, and the rec is (correctly, but uselessly)
// reported stale forever. Recording via ledger.Fingerprint while the CLI classifies via
// PlanHash is precisely that bug — this test would have shipped it.
func liveFingerprint(t *testing.T, id string) string {
	t.Helper()
	snap, _, ok := assembleSnapshot("native", os.Stderr)
	if !ok {
		t.Fatal("assemble snapshot failed")
	}
	for _, c := range snap.Catalog {
		if c.ID == id {
			if fp := planHashFingerprint(c); fp != "" {
				return fp
			}
			return ledger.Fingerprint(c)
		}
	}
	t.Fatalf("rec %q not in catalog", id)
	return ""
}
