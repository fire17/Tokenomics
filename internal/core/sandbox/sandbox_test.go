package sandbox

import (
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/collide"
	"tokenomics/internal/core/install"
	"tokenomics/internal/core/ledger"
	"tokenomics/internal/core/providers"
	"tokenomics/internal/core/snapshot"
)

func shippedCatalog(t *testing.T) []snapshot.CatalogEntry {
	t.Helper()
	var out []snapshot.CatalogEntry
	for _, r := range providers.DefaultCatalog().List() {
		// Category is LOAD-BEARING: it is what tells the harness a rec is a practice with no
		// artifact to install. Dropping it here (as this fixture first did) makes every
		// practice rec look like a missing-spec backlog item.
		out = append(out, snapshot.CatalogEntry{
			ID: r.ID, Title: r.Title, Category: r.Category, IncompatibleWith: r.IncompatibleWith,
		})
	}
	return out
}

func buildPlan(t *testing.T) Plan {
	t.Helper()
	cat := shippedCatalog(t)
	return BuildTestPlan(cat, collide.AnalyzeCatalog(cat), DefaultImage())
}

func findCase(p Plan, id string) (Case, bool) {
	for _, c := range p.Cases {
		if c.ID == id {
			return c, true
		}
	}
	return Case{}, false
}

// TestCoexistCase_BothOrdersAndProbesTheFirstRec is the load-bearing test of the harness.
//
// collide predicts semble and codebase-memory-mcp both rewrite ~/.claude.json#mcpServers.
// The predicted failure is that the SECOND install overwrites the FIRST rec's entry. So:
//
//  1. both install orders must be planned — A-then-B and B-then-A fail differently, and
//     one order proves half of nothing;
//  2. each case must probe the FIRST-installed rec with MustBeActive — a harness that only
//     checks the rec it just installed would watch the clobber happen and report success.
func TestCoexistCase_BothOrdersAndProbesTheFirstRec(t *testing.T) {
	p := buildPlan(t)

	for _, want := range []struct{ first, second string }{
		{"semble", "codebase-memory-mcp"},
		{"codebase-memory-mcp", "semble"},
	} {
		id := "coexist:" + want.first + "+" + want.second
		c, ok := findCase(p, id)
		if !ok {
			t.Fatalf("missing case %q — both install orders must be planned", id)
		}
		if c.Kind != KindCoexist || c.Expect != ExpectAllActive {
			t.Fatalf("%s: kind=%q expect=%q, want coexist/all-active", id, c.Kind, c.Expect)
		}
		// Install order is exactly as named.
		if len(c.Steps) != 2 || c.Steps[0].RecID != want.first || c.Steps[1].RecID != want.second {
			t.Fatalf("%s: steps = %+v, want %s then %s", id, c.Steps, want.first, want.second)
		}
		// THE assertion: the first rec must be probed and required active AFTER the second
		// install rewrote the shared file.
		var firstProbe *Probe
		for i := range c.Probes {
			if c.Probes[i].RecID == want.first {
				firstProbe = &c.Probes[i]
			}
		}
		if firstProbe == nil {
			t.Fatalf("%s: the FIRST-installed rec is not probed — the clobber would go unnoticed", id)
		}
		if !firstProbe.MustBeActive {
			t.Fatalf("%s: probe on %s does not assert it is still active — that is the whole test", id, want.first)
		}
		if len(firstProbe.Signatures) == 0 {
			t.Fatalf("%s: probe on %s has no activation signatures", id, want.first)
		}
	}
}

// TestJudge_CatchesTheSilentClobber: the exact predicted failure — the second rec installs
// fine, but the first one is gone. Both installs "succeeded"; the pair is still broken. A
// judge that trusted install success would pass this.
func TestJudge_CatchesTheSilentClobber(t *testing.T) {
	p := buildPlan(t)
	c, ok := findCase(p, "coexist:semble+codebase-memory-mcp")
	if !ok {
		t.Fatal("missing the coexist case")
	}

	clobbered := Outcome{
		CaseID:    c.ID,
		InstallOK: map[string]bool{"semble": true, "codebase-memory-mcp": true},  // both "worked"
		Active:    map[string]bool{"semble": false, "codebase-memory-mcp": true}, // but semble is GONE
	}
	v := Judge(c, clobbered)
	if v.Pass {
		t.Fatal("judge passed a run where the first rec was silently clobbered — both installs reported OK, so install status alone must never be the verdict")
	}
	if !strings.Contains(v.Reason, "semble") {
		t.Fatalf("verdict must name the rec that vanished, got %q", v.Reason)
	}

	healthy := Outcome{
		CaseID:    c.ID,
		InstallOK: map[string]bool{"semble": true, "codebase-memory-mcp": true},
		Active:    map[string]bool{"semble": true, "codebase-memory-mcp": true},
	}
	if v := Judge(c, healthy); !v.Pass {
		t.Fatalf("a run where both recs are active must pass, got %q", v.Reason)
	}
}

// TestRefusalCase: an incompatible pair asserts a REFUSAL. Not refusing is the failure.
func TestRefusalCase(t *testing.T) {
	p := buildPlan(t)
	c, ok := findCase(p, "refusal:claude-codex-deferral+codex-utilization")
	if !ok {
		t.Fatalf("missing refusal case for the authored-incompatible pair; cases = %d", len(p.Cases))
	}
	if c.Expect != ExpectRefused {
		t.Fatalf("expect = %q, want %q", c.Expect, ExpectRefused)
	}
	if v := Judge(c, Outcome{CaseID: c.ID, Refused: true}); !v.Pass {
		t.Fatalf("a refused incompatible install must PASS, got %q", v.Reason)
	}
	v := Judge(c, Outcome{CaseID: c.ID, Refused: false})
	if v.Pass {
		t.Fatal("an incompatible pair that was NOT refused must fail the case")
	}
	if !strings.Contains(v.Reason, "NOT REFUSED") {
		t.Fatalf("verdict should say the block did not happen, got %q", v.Reason)
	}
}

// TestSoloBaselines: every rec with an authored spec gets a baseline case, ranked above
// pair work. Without a baseline, a pair failure is uninterpretable.
func TestSoloBaselines(t *testing.T) {
	p := buildPlan(t)
	for _, id := range install.SpecIDs() {
		c, ok := findCase(p, "solo:"+id)
		if !ok {
			t.Fatalf("no baseline case for %q, which HAS an install spec", id)
		}
		if c.Kind != KindSolo || len(c.Steps) != 1 || c.Steps[0].PlanHash == "" {
			t.Fatalf("solo:%s malformed: %+v", id, c)
		}
	}
	// Baselines run first.
	if len(p.Cases) > 0 && !strings.HasPrefix(p.Cases[0].ID, "solo:") {
		t.Fatalf("plan must lead with baselines, got %q", p.Cases[0].ID)
	}
}

// TestMergeLossPairIsRunnable is a PROGRESS LOCK. Both halves of the semble +
// codebase-memory-mcp pair now carry authored install specs (P2a, 05dee64), so the only
// pair in the product where a real merge-loss bug can be CAUGHT rather than predicted is
// executable in both install orders.
//
// It is asserted, not assumed: if a spec is ever removed or renamed, this pair silently
// stops being testable and the collision goes back to being a prediction. That regression
// must break a test, not a sandbox run nobody scheduled.
func TestMergeLossPairIsRunnable(t *testing.T) {
	p := buildPlan(t)
	for _, id := range []string{
		"coexist:semble+codebase-memory-mcp",
		"coexist:codebase-memory-mcp+semble",
	} {
		c, ok := findCase(p, id)
		if !ok {
			t.Fatalf("missing %q", id)
		}
		if executable, why := IsExecutable(c); !executable {
			t.Fatalf("%s must be RUNNABLE — both recs have install specs now: %s", id, why)
		}
		for _, st := range c.Steps {
			if st.PlanHash == "" {
				t.Fatalf("%s: step for %s has no plan hash", id, st.RecID)
			}
		}
	}
}

// TestPracticeRecsAreNotInstallable_NotBacklog is LANE-P2A's finding against this harness,
// pinned so it cannot come back.
//
// claude-codex-deferral and codex-utilization are PRACTICES ("defer work to Codex workers",
// "use the plan you're paying for") — `extended` and `method` recs. There is no artifact, so
// no install spec can EVER be authored, so no sandbox case can ever run. Reporting them as
// "blocked: waiting on a P2a spec" — which this harness did — asks another lane for
// something that cannot exist and parks it on the board forever, making a COMPLETE plan look
// permanently unfinished.
//
// They must classify as not-installable, with a reason that says where the real proof lives:
// the incompatibility is economic (both pull the same routing lever, so counting both
// double-counts the saving), and the compounding engine enforces it — an engine unit test,
// not a container.
func TestPracticeRecsAreNotInstallable_NotBacklog(t *testing.T) {
	p := buildPlan(t)
	c, ok := findCase(p, "refusal:claude-codex-deferral+codex-utilization")
	if !ok {
		t.Fatal("the known collision case must be in the plan whether or not it can run")
	}
	if c.Status != StatusNotInstallable {
		t.Fatalf("status = %q, want %q — a practice rec can never gain an install spec, so calling it spec-missing is a lie of scheduling",
			c.Status, StatusNotInstallable)
	}
	for _, want := range []string{"PRACTICE", "nothing to install", "ECONOMIC", "compounding engine"} {
		if !strings.Contains(c.StatusReason, want) {
			t.Fatalf("status reason must explain that nothing is installable and where the real proof lives (missing %q): %q", want, c.StatusReason)
		}
	}

	// And it must NOT be reported as a spec-missing work item.
	_, specMissing, notInstallable := Runnable(p)
	for _, s := range specMissing {
		if s.ID == c.ID {
			t.Fatal("a practice-rec case must never land in the spec-missing backlog — that item can never be closed")
		}
	}
	var found bool
	for _, n := range notInstallable {
		if n.ID == c.ID {
			found = true
		}
	}
	if !found {
		t.Fatal("a case that can never run must still be REPORTED (not-installable), not omitted")
	}
}

// TestPlanPartitionsExactly: every case lands in exactly one bucket. A case that cannot run
// stays in the plan, visibly, rather than being dropped so the plan can look complete —
// silent truncation reads as coverage.
func TestPlanPartitionsExactly(t *testing.T) {
	p := buildPlan(t)
	runnable, specMissing, notInstallable := Runnable(p)
	if got := len(runnable) + len(specMissing) + len(notInstallable); got != len(p.Cases) {
		t.Fatalf("Runnable dropped cases: %d+%d+%d = %d, want %d",
			len(runnable), len(specMissing), len(notInstallable), got, len(p.Cases))
	}
	for _, c := range p.Cases {
		switch c.Status {
		case StatusRunnable:
			if c.StatusReason != "" {
				t.Fatalf("%s: a runnable case needs no excuse, got %q", c.ID, c.StatusReason)
			}
		case StatusSpecMissing, StatusNotInstallable:
			if c.StatusReason == "" {
				t.Fatalf("%s: a case that cannot run MUST say why", c.ID)
			}
		default:
			t.Fatalf("%s: unknown status %q", c.ID, c.Status)
		}
	}
}

// TestReceipts_FeedTheLedgerWithTheHashWeInstalledFrom: a sandbox verification must be
// stamped with the PlanHash it ACTUALLY installed from — the ledger stales a pass whose
// fingerprint no longer matches, so a recomputed hash would let a run performed against an
// edited recipe masquerade as current evidence.
func TestReceipts_FeedTheLedgerWithTheHashWeInstalledFrom(t *testing.T) {
	p := buildPlan(t)
	c, ok := findCase(p, "solo:semble")
	if !ok {
		t.Fatal("missing solo:semble")
	}
	now := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)

	pass := Outcome{CaseID: c.ID, InstallOK: map[string]bool{"semble": true}, Active: map[string]bool{"semble": true}}
	receipts, verifications := Receipts(c, pass, Judge(c, pass), now)

	if len(receipts) != 1 || receipts[0].RecID != "semble" || !receipts[0].OK {
		t.Fatalf("receipt = %+v, want one OK receipt for semble", receipts)
	}
	if len(verifications) != 1 || verifications[0].Result != ledger.ResultPass || verifications[0].Source != "sandbox" {
		t.Fatalf("verification = %+v, want one sandbox pass", verifications)
	}
	want := c.Steps[0].PlanHash
	if want == "" {
		t.Fatal("guard: semble's plan hash should be non-empty")
	}
	if verifications[0].Fingerprint != want {
		t.Fatalf("verification fingerprint = %q, want the plan hash we installed from (%q)", verifications[0].Fingerprint, want)
	}

	// A FAILING run still produces evidence — "we tried and it broke" is a fact.
	fail := Outcome{CaseID: c.ID, InstallOK: map[string]bool{"semble": true}, Active: map[string]bool{"semble": false}}
	_, failVerifications := Receipts(c, fail, Judge(c, fail), now)
	if len(failVerifications) != 1 || failVerifications[0].Result != ledger.ResultFail {
		t.Fatalf("a failed case must record a FAIL verification, got %+v", failVerifications)
	}

	// A refusal case proves something about the ENGINE, not about the rec — it must record
	// no verification, or the ledger inflates with evidence it never earned.
	rc, ok := findCase(p, "refusal:claude-codex-deferral+codex-utilization")
	if !ok {
		t.Fatal("missing refusal case")
	}
	_, refusalVerifications := Receipts(rc, Outcome{CaseID: rc.ID, Refused: true}, Judge(rc, Outcome{CaseID: rc.ID, Refused: true}), now)
	if len(refusalVerifications) != 0 {
		t.Fatalf("a refusal case must not verify a rec as working, got %+v", refusalVerifications)
	}
}

// TestReceipts_StampedNotRecomputed pins the PlanHash-namespace contract (LANE-P2A §6c):
// the verification's Fingerprint is a VERBATIM COPY of the receipt's PlanHash, and the
// receipt records what the runner ACTUALLY INSTALLED FROM — not what the plan pinned, and
// never a hash re-derived at write time.
//
// The failure this prevents: a spec is edited AFTER a passing sandbox run. A recomputed
// hash would derive from TODAY's spec, match the stored verification, and silently
// RE-VALIDATE a pass that the edit invalidated. Stamped at install, the hash stops matching
// the moment the spec changes and the rec correctly falls back to installed-untested.
func TestReceipts_StampedNotRecomputed(t *testing.T) {
	p := buildPlan(t)
	c, ok := findCase(p, "solo:semble")
	if !ok {
		t.Fatal("missing solo:semble")
	}
	now := time.Date(2026, 7, 13, 12, 0, 0, 0, time.UTC)
	planned := c.Steps[0].PlanHash

	// PLAN DRIFT: the runner installed from a DIFFERENT recipe than the plan pinned (the
	// spec was edited between plan-build and run). We must record what actually ran.
	drifted := Outcome{
		CaseID:            c.ID,
		InstallOK:         map[string]bool{"semble": true},
		Active:            map[string]bool{"semble": true},
		InstalledPlanHash: map[string]string{"semble": "hash-of-what-actually-ran"},
	}
	receipts, verifications := Receipts(c, drifted, Judge(c, drifted), now)

	if receipts[0].PlanHash != "hash-of-what-actually-ran" {
		t.Fatalf("receipt must record the hash ACTUALLY installed from, got %q (planned was %q)",
			receipts[0].PlanHash, planned)
	}
	if receipts[0].PlanHash == planned {
		t.Fatal("guard: the drift case must not coincide with the planned hash")
	}
	if !strings.Contains(receipts[0].Detail, "PLAN DRIFT") {
		t.Fatalf("a plan/run hash mismatch must be stated, not swallowed: %q", receipts[0].Detail)
	}
	// The verification copies the receipt's hash VERBATIM — same namespace by construction.
	if verifications[0].Fingerprint != receipts[0].PlanHash {
		t.Fatalf("verification fingerprint %q must be a verbatim copy of the receipt's plan hash %q",
			verifications[0].Fingerprint, receipts[0].PlanHash)
	}

	// No drift reported by the runner → fall back to the planned hash, no false alarm.
	quiet := Outcome{CaseID: c.ID, InstallOK: map[string]bool{"semble": true}, Active: map[string]bool{"semble": true}}
	receipts, verifications = Receipts(c, quiet, Judge(c, quiet), now)
	if receipts[0].PlanHash != planned || verifications[0].Fingerprint != planned {
		t.Fatalf("without a runner-reported hash, fall back to the planned one: receipt=%q verification=%q want=%q",
			receipts[0].PlanHash, verifications[0].Fingerprint, planned)
	}
	if strings.Contains(receipts[0].Detail, "PLAN DRIFT") {
		t.Fatal("no drift must not report drift")
	}
}

// TestImage_PlaceholderDigestIsRejected: the digest is UNRESOLVED (resolving it needs a
// registry this package must not touch). Validate must fail closed on it, so nobody can
// run the sandbox against a floating base and mistake the results for evidence.
func TestImage_PlaceholderDigestIsRejected(t *testing.T) {
	img := DefaultImage()
	err := img.Validate()
	if err == nil {
		t.Fatal("the placeholder digest must be REJECTED — an unpinned base makes every result incomparable")
	}
	if !strings.Contains(err.Error(), "PLACEHOLDER") {
		t.Fatalf("error must name the placeholder, got %v", err)
	}

	img.Digest = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := img.Validate(); err != nil {
		t.Fatalf("a real digest must validate: %v", err)
	}

	img.Digest = "not-a-digest"
	if err := img.Validate(); err == nil {
		t.Fatal("a non-sha256 digest must be rejected")
	}
}

// TestImage_MinimalByContract: the base image ships `code` + tokenomics and NOTHING else.
// An extra package is a confounder — a rec that silently depends on it passes here and
// fails on a user's machine, and the sandbox has certified a lie.
func TestImage_MinimalByContract(t *testing.T) {
	df := DefaultImage().Dockerfile()
	for _, forbidden := range []string{"apt-get install", "apt install", "pip install", "npm install", "brew install", "curl ", "wget "} {
		if strings.Contains(df, forbidden) {
			t.Fatalf("base image must install nothing beyond code+tokenomics; found %q:\n%s", forbidden, df)
		}
	}
	if !strings.Contains(df, "/usr/local/bin/code") || !strings.Contains(df, "/usr/local/bin/tokenomics") {
		t.Fatalf("image must carry code + tokenomics:\n%s", df)
	}
	if !strings.Contains(df, "USER tester") {
		t.Fatal("image must run as a non-root user: an install that only works as root is a bug we want to SEE")
	}
	if !strings.Contains(df, "@sha256:") {
		t.Fatal("base must be digest-pinned, never tag-pinned")
	}
}

// TestDeterminism: the plan and the image are pure data — same input, same bytes, always.
// A harness whose plan wobbles between runs cannot attribute a red result to the code.
func TestDeterminism(t *testing.T) {
	cat := shippedCatalog(t)
	m := collide.AnalyzeCatalog(cat)

	first := BuildTestPlan(cat, m, DefaultImage())
	for i := 0; i < 5; i++ {
		again := BuildTestPlan(cat, m, DefaultImage())
		if len(again.Cases) != len(first.Cases) {
			t.Fatalf("run %d: case count changed %d → %d", i, len(first.Cases), len(again.Cases))
		}
		for j := range first.Cases {
			if again.Cases[j].ID != first.Cases[j].ID {
				t.Fatalf("run %d: case order changed at %d: %q vs %q", i, j, first.Cases[j].ID, again.Cases[j].ID)
			}
		}
	}
	// Two INDEPENDENTLY constructed images must fingerprint identically — that is what
	// makes a verification receipt re-checkable months later. (Bound to variables, not
	// compared inline: `f() != f()` reads to a linter as x != x, and it isn't.)
	fpA := DefaultImage().Fingerprint()
	fpB := DefaultImage().Fingerprint()
	if fpA != fpB {
		t.Fatalf("image fingerprint is not stable: %q vs %q", fpA, fpB)
	}
	if first.Provenance != "authored" {
		t.Fatalf("provenance = %q, want authored — nothing here has ever run", first.Provenance)
	}
}
