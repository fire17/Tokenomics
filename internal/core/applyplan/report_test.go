package applyplan

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/testutil/goldentest"
)

// buildApplyReport runs a full Phase-1 apply (NoopExecutor) over a fixture and
// returns the cr2 report plus the pieces a golden/cross-check needs.
func buildApplyReport(t *testing.T, pol policy.Policy, snapEntries []entry, effCur, effDes float64, fromCache bool) policy.CentralReport {
	t.Helper()
	snap := mkSnap(snapEntries...)
	plan := Plan(pol, snap, fixedNow)
	res := NoopExecutor{}.Apply(context.Background(), plan)
	return BuildReconcileReport(pol, "test-policy.yml", snap, plan, res, effCur, effDes, fromCache, fixedNow)
}

// TestBuildReconcileReport_CR2_Golden (VAL-GOLDEN-005) byte-freezes the FULL cr2
// report shape built by applyplan.BuildReconcileReport — policy.CentralReport
// {Reconcile *policy.ReconcileBrief} with per-rec policy.RecOutcome{State;
// Known,Detected,Compliant,PendingRestart; Err} — through the single repo helper
// (VAL-GOLDEN-001). It carries schema_version "cr2" and RecOutcome fields, NOT
// the phantom applyplan.Report/RecCompliance (RES-5). The golden is co-located
// with its PRODUCER (applyplan) — policy cannot import applyplan (one-way import,
// a cycle otherwise), and policy already owns a report-ONLY central_report_cr2
// golden (no Reconcile), so the apply-path report lives here to avoid collision.
func TestBuildReconcileReport_CR2_Golden(t *testing.T) {
	// A fixture exercising every RecOutcome shape: required-present (compliant),
	// required-absent (drift), forbidden-present (non-compliant + controlled Err),
	// optional-absent (compliant). Fixed clock via fixedNow keeps generated_at
	// deterministic.
	pol := mkPolicy(
		"2026-07-02T1",
		tool{id: "req-present", state: policy.StateRequired},
		tool{id: "req-absent", state: policy.StateRequired},
		tool{id: "forb-present", state: policy.StateForbidden},
		tool{id: "opt-absent", state: policy.StateOptional},
	)
	rep := buildApplyReport(t, pol, []entry{
		{id: "req-present", present: true, mult: 2},
		{id: "forb-present", present: true, mult: 1.5},
	}, 1.0, 2.0, false)

	got, err := rep.JSON()
	if err != nil {
		t.Fatalf("CentralReport.JSON: %v", err)
	}
	// Guard the RES-5 shape invariants before freezing the bytes.
	if rep.SchemaVersion != "cr2" {
		t.Fatalf("schema_version = %q, want cr2", rep.SchemaVersion)
	}
	if strings.Contains(string(got), "RecCompliance") {
		t.Errorf("cr2 report must NOT carry the phantom RecCompliance field")
	}
	goldentest.Assert(t, got, "central_report_cr2.golden")
}

// VAL-RECONCILE-010: BuildReconcileReport returns a cr2 CentralReport with
// Reconcile populated (never nil on the apply path).
func TestBuildReconcileReport_CR2_ReconcilePopulated(t *testing.T) {
	pol := mkPolicy(
		"2026-07-02T1",
		tool{id: "a", state: policy.StateRequired},
		tool{id: "b", state: policy.StateForbidden},
	)
	rep := buildApplyReport(t, pol, []entry{
		{id: "a", present: true, mult: 2},
		{id: "b", present: false},
	}, 1.0, 2.0, false)

	if rep.SchemaVersion != "cr2" {
		t.Errorf("schema_version = %q, want cr2", rep.SchemaVersion)
	}
	if rep.Reconcile == nil {
		t.Fatalf("Reconcile is nil — apply must populate it (VAL-RECONCILE-010)")
	}
	if got := len(rep.Reconcile.PerRec); got != len(pol.Tools) {
		t.Errorf("per_rec has %d entries, want %d", got, len(pol.Tools))
	}
	if rep.Reconcile.PolicyRev != "2026-07-02T1" {
		t.Errorf("policy_rev = %q, want the policy rev", rep.Reconcile.PolicyRev)
	}
	// The report-only builder never sets Reconcile (structurally cr1 body).
	base := policy.BuildCentralReport(pol, "test-policy.yml", mkSnap(), fixedNow)
	if base.Reconcile != nil {
		t.Errorf("policy (report-only) path must leave Reconcile nil")
	}
}

// VAL-RECONCILE-011: Delta == EffDesired/EffCurrent and Formula is shipped
// verbatim. Hand-computed golden.
func TestReconcile_Delta_And_Formula(t *testing.T) {
	pol := mkPolicy("r1", tool{id: "a", state: policy.StateRequired})
	// eff_current = 1.5, eff_desired = 3.0 → delta = 2.0 exactly.
	const effCur, effDes = 1.5, 3.0
	rep := buildApplyReport(t, pol, []entry{{id: "a", present: true}}, effCur, effDes, false)

	br := rep.Reconcile
	if br == nil {
		t.Fatal("nil reconcile")
	}
	if br.EffCurrent != effCur || br.EffDesired != effDes {
		t.Errorf("eff pair = (%v,%v), want (%v,%v)", br.EffCurrent, br.EffDesired, effCur, effDes)
	}
	wantDelta := effDes / effCur // 2.0
	if br.Delta != wantDelta {
		t.Errorf("delta = %v, want %v (EffDesired/EffCurrent)", br.Delta, wantDelta)
	}
	wantFormula := fmt.Sprintf("delta = eff_desired / eff_current = %.6f / %.6f = %.6f", effDes, effCur, wantDelta)
	if br.Formula != wantFormula {
		t.Errorf("formula = %q, want verbatim %q", br.Formula, wantFormula)
	}

	// Golden of the whole reconcile brief (fixed generated_at via fixedNow).
	pretty, err := json.MarshalIndent(br, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "reconcile_brief.golden", pretty)
}

// VAL-RECONCILE-012: Tools[]/Summary are projected from the SAME per_rec verdicts
// — every Tools[i].Compliant equals its per_rec entry, and Summary.FullyCompliant
// equals Reconcile.Converged. Uses a forbidden-present (non-compliant) tool so the
// cross-check is non-trivial.
func TestReconcile_ToolsSummaryProjectedFromPerRec(t *testing.T) {
	pol := mkPolicy(
		"r",
		tool{id: "req-ok", state: policy.StateRequired},    // present → compliant
		tool{id: "req-miss", state: policy.StateRequired},  // absent → non-compliant
		tool{id: "forb-bad", state: policy.StateForbidden}, // present → non-compliant
		tool{id: "opt", state: policy.StateOptional},       // absent → compliant
	)
	rep := buildApplyReport(t, pol, []entry{
		{id: "req-ok", present: true},
		{id: "forb-bad", present: true},
	}, 1.0, 1.2, false)

	br := rep.Reconcile
	if br == nil {
		t.Fatal("nil reconcile")
	}

	// Index per_rec by id.
	perRec := map[string]policy.RecOutcome{}
	for _, r := range br.PerRec {
		perRec[r.ID] = r
	}
	// Every Tools[i].Compliant matches its per_rec entry (identical by construction).
	for _, tc := range rep.Tools {
		pr, ok := perRec[tc.ID]
		if !ok {
			t.Errorf("Tools[%s] has no per_rec counterpart", tc.ID)
			continue
		}
		if tc.Compliant != pr.Compliant {
			t.Errorf("%s: Tools.Compliant=%v != per_rec.Compliant=%v", tc.ID, tc.Compliant, pr.Compliant)
		}
		if tc.Present != pr.Detected {
			t.Errorf("%s: Tools.Present=%v != per_rec.Detected=%v", tc.ID, tc.Present, pr.Detected)
		}
	}
	// Summary.FullyCompliant ≡ Converged.
	if rep.Summary.FullyCompliant != br.Converged {
		t.Errorf("Summary.FullyCompliant=%v != Converged=%v", rep.Summary.FullyCompliant, br.Converged)
	}
	// This fixture has drift, so both must be false.
	if br.Converged {
		t.Errorf("Converged=true, want false (req-miss absent + forb-bad present)")
	}
	// The forbidden-present tool is non-compliant with the enforcement-deferred note.
	if pr := perRec["forb-bad"]; pr.Compliant || pr.Err == "" {
		t.Errorf("forb-bad: want non-compliant with an err note, got compliant=%v err=%q", pr.Compliant, pr.Err)
	}
	// applied_rev is empty while drift remains.
	if br.AppliedRev != "" {
		t.Errorf("applied_rev = %q, want empty while drift remains", br.AppliedRev)
	}
}

// A fully-converged apply reports Converged==true, FullyCompliant==true, and
// applied_rev == policy_rev.
func TestReconcile_Converged(t *testing.T) {
	pol := mkPolicy(
		"rev-9",
		tool{id: "a", state: policy.StateRequired},
		tool{id: "b", state: policy.StateOptional},
	)
	rep := buildApplyReport(t, pol, []entry{
		{id: "a", present: true},
		{id: "b", present: false},
	}, 2.0, 2.0, false)
	br := rep.Reconcile
	if !br.Converged || !rep.Summary.FullyCompliant {
		t.Errorf("want converged; got Converged=%v FullyCompliant=%v", br.Converged, rep.Summary.FullyCompliant)
	}
	if br.AppliedRev != "rev-9" {
		t.Errorf("applied_rev = %q, want policy_rev on convergence", br.AppliedRev)
	}
	if br.Delta != 1.0 {
		t.Errorf("delta = %v, want 1.0 when already at desired", br.Delta)
	}
}

// VAL-HEADLESS-007: RecOutcome.Err is a CONTROLLED, secret-free string — for a
// forbidden-present tool under the Phase-1 NoopExecutor it is EXACTLY the honest
// enforcement-deferred note, never a captured subprocess stderr. This drives a
// full Phase-1 apply (NoopExecutor emits no per-step Err), so the only Err on the
// report comes from report.go's controlled forbidden-present branch.
func TestReconcile_ForbiddenPresent_ControlledErr(t *testing.T) {
	const wantErr = "forbidden-present (enforcement deferred)"
	pol := mkPolicy(
		"rev-fp",
		tool{id: "req-ok", state: policy.StateRequired},
		tool{id: "forb-present", state: policy.StateForbidden}, // present → non-compliant + err note
		tool{id: "forb-absent", state: policy.StateForbidden},  // absent → compliant, no err
	)
	rep := buildApplyReport(t, pol, []entry{
		{id: "req-ok", present: true},
		{id: "forb-present", present: true},
	}, 1.0, 1.5, false)

	perRec := map[string]policy.RecOutcome{}
	for _, r := range rep.Reconcile.PerRec {
		perRec[r.ID] = r
	}

	// The forbidden-present tool carries EXACTLY the controlled string.
	fp := perRec["forb-present"]
	if fp.Err != wantErr {
		t.Errorf("forb-present err = %q, want the controlled string %q", fp.Err, wantErr)
	}
	if fp.Compliant {
		t.Errorf("forb-present must be non-compliant")
	}
	// No captured-subprocess markers ever leak into the err field.
	for _, marker := range []string{"\n", "exit status", "/bin/", "command not found", "panic:", "\x1b"} {
		if strings.Contains(fp.Err, marker) {
			t.Errorf("err %q contains a raw-stderr marker %q — must be a controlled string", fp.Err, marker)
		}
	}
	// A compliant tool (required-present) and an absent-forbidden tool omit err.
	if perRec["req-ok"].Err != "" {
		t.Errorf("compliant req-ok must omit err; got %q", perRec["req-ok"].Err)
	}
	if perRec["forb-absent"].Err != "" {
		t.Errorf("absent-forbidden forb-absent must omit err; got %q", perRec["forb-absent"].Err)
	}

	// Golden of the err field on the JSON surface: the report bytes carry the
	// controlled string verbatim under per_rec[].err and nothing subprocess-shaped.
	raw, err := rep.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"err": "`+wantErr+`"`) {
		t.Errorf("report JSON missing the controlled err string:\n%s", raw)
	}
}
