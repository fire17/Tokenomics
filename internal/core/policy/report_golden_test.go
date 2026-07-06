package policy

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/testutil/goldentest"
)

// checkGolden compares got against testdata/<name> through the single repo
// helper (VAL-GOLDEN-001). These cr1/cr2 CentralReport goldens predate the
// testdata/golden layout, so they are compared in place via AssertFile.
func checkGolden(t *testing.T, name string, got []byte) {
	t.Helper()
	goldentest.AssertFile(t, got, filepath.Join("testdata", name))
}

// v1FixturePolicy is the VAL-HEADLESS-002 v1 policy: a mix of desired-omitted,
// explicit desired:false, and an unknown id — the same shape TestPolicy_
// CentralReport drives, frozen here for the cr1↔cr2 byte-stability golden.
func v1FixturePolicy() Policy {
	f := false
	return Policy{
		Version:      1,
		Organization: "Acme",
		Tools: []ToolPolicy{
			{ID: "cship"},
			{ID: "ponytail"},
			{ID: "caveman", Desired: &f, Note: "opted out"},
			{ID: "plan-arbitrage"},
			{ID: "ghost-tool"},
		},
	}
}

var fixedReportTime = time.Date(2026, 7, 2, 12, 0, 0, 0, time.UTC)

// VAL-POLICY-017: CentralReportSchemaVersion is "cr2" and a v1 policy's report is
// byte-identical to the shipped cr1 golden except the schema_version value.
// VAL-POLICY-018: `reconcile` is omitted on the report-only path.
func TestCentralReport_CR2_ByteStableOverCR1(t *testing.T) {
	if CentralReportSchemaVersion != "cr2" {
		t.Fatalf("CentralReportSchemaVersion = %q, want cr2", CentralReportSchemaVersion)
	}
	r := BuildCentralReport(v1FixturePolicy(), "/etc/tokenomic_choices.yml", sampleSnapshot(), fixedReportTime)
	got, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "central_report_cr2.golden", got)

	// The cr1 golden is the shipped reference: the cr2 bytes with only the
	// schema_version value swapped back. Freezing both lets the diff prove
	// "nothing else moved".
	cr1 := bytes.Replace(got, []byte(`"schema_version": "cr2"`), []byte(`"schema_version": "cr1"`), 1)
	checkGolden(t, "central_report_cr1.golden", cr1)

	// Diff line-by-line: EXACTLY one line differs and it is the schema_version.
	cr1Golden, err := os.ReadFile(filepath.Join("testdata", "central_report_cr1.golden"))
	if err != nil {
		t.Fatalf("read cr1 golden (regenerate with UPDATE_GOLDEN=1): %v", err)
	}
	diffs := diffLines(string(cr1Golden), string(got))
	if len(diffs) != 1 {
		t.Fatalf("cr1→cr2 changed %d lines, want exactly 1 (schema_version): %v", len(diffs), diffs)
	}
	if !strings.Contains(diffs[0], "schema_version") {
		t.Errorf("the single changed line is not schema_version: %q", diffs[0])
	}

	// VAL-POLICY-018: no `reconcile` key on the policy path.
	var m map[string]any
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["reconcile"]; ok {
		t.Errorf("report-only path must omit `reconcile`; present: %v", m["reconcile"])
	}
	if r.Reconcile != nil {
		t.Errorf("BuildCentralReport must leave Reconcile nil; got %+v", r.Reconcile)
	}
}

// diffLines returns the "b" side of every line index where a and b differ.
func diffLines(a, b string) []string {
	al, bl := strings.Split(a, "\n"), strings.Split(b, "\n")
	var out []string
	n := len(al)
	if len(bl) > n {
		n = len(bl)
	}
	for i := 0; i < n; i++ {
		var av, bv string
		if i < len(al) {
			av = al[i]
		}
		if i < len(bl) {
			bv = bl[i]
		}
		if av != bv {
			out = append(out, bv)
		}
	}
	return out
}

// VAL-POLICY-019: PolicyMeta.Rev is echoed on BOTH the policy and apply paths —
// not only via ReconcileBrief.PolicyRev (nil on the report-only path).
func TestPolicyMeta_Rev_EchoedBothPaths(t *testing.T) {
	pol := v1FixturePolicy()
	pol.Version = 2
	pol.Rev = "2026-07-02T7"

	// `policy` path: rev present in policy block, reconcile nil.
	rep := BuildCentralReport(pol, "p", sampleSnapshot(), fixedReportTime)
	if rep.Policy.Rev != "2026-07-02T7" {
		t.Fatalf("policy path: PolicyMeta.Rev = %q, want the policy rev", rep.Policy.Rev)
	}
	pj, _ := rep.JSON()
	if !hasNestedKey(t, pj, "policy", "rev") {
		t.Errorf("policy path report missing policy.rev:\n%s", pj)
	}

	// `apply` path: same builder feeds the base report, then applyplan attaches
	// the brief. Rev must STILL be in the policy block (not only reconcile).
	rep.Reconcile = &ReconcileBrief{PolicyRev: pol.Rev, AppliedRev: pol.Rev, PerRec: []RecOutcome{}, Formula: "n/a"}
	aj, _ := rep.JSON()
	if !hasNestedKey(t, aj, "policy", "rev") {
		t.Errorf("apply path report missing policy.rev:\n%s", aj)
	}
	if !hasNestedKey(t, aj, "reconcile", "policy_rev") {
		t.Errorf("apply path report missing reconcile.policy_rev:\n%s", aj)
	}
}

func hasNestedKey(t *testing.T, data []byte, outer, inner string) bool {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatal(err)
	}
	o, ok := m[outer].(map[string]any)
	if !ok {
		return false
	}
	_, ok = o[inner]
	return ok
}

// reconcileFixtureReport is a fully-populated cr2 apply report used by the
// ReconcileBrief/RecOutcome/Violation golden and shape assertions.
func reconcileFixtureReport() CentralReport {
	pol := v1FixturePolicy()
	pol.Version = 2
	pol.Rev = "2026-07-02T3"
	r := BuildCentralReport(pol, "/etc/tokenomic_choices.yml", sampleSnapshot(), fixedReportTime)
	r.Reconcile = &ReconcileBrief{
		PolicyRev:  "2026-07-02T3",
		AppliedRev: "2026-07-02T3",
		PerRec: []RecOutcome{
			{ID: "cship", State: StateRequired, Known: true, Detected: true, Compliant: true},
			{ID: "ponytail", State: StateRequired, Known: true, Detected: false, Compliant: false, PendingRestart: true, Err: "install pending harness restart"},
			{ID: "caveman", State: StateForbidden, Known: true, Detected: true, Compliant: false},
			{ID: "plan-arbitrage", State: StateOptional, Known: true, Detected: true, Compliant: true},
		},
		Violations: []Violation{
			{Kind: "sensitive-auth", Detail: "sensitive repo on disallowed auth mode (personal); required one of: api, enterprise"},
		},
		Converged:  false,
		FromCache:  false,
		EffCurrent: 3.6,
		EffDesired: 7.2,
		Delta:      2.0,
		Formula:    "delta = eff_desired / eff_current = 7.2 / 3.6 = 2.0",
	}
	return r
}

// VAL-POLICY-020: ReconcileBrief serializes to the RES-5 shape with exactly the
// keys policy_rev, applied_rev, per_rec, violations(omitempty), converged,
// from_cache, eff_current, eff_desired, delta, formula.
// VAL-POLICY-021: RecOutcome uses {id, state, known, detected, compliant,
// pending_restart, err(omitempty)} — typed State + booleans, not string fields.
// VAL-POLICY-022: Violation{kind, detail} omitempty and secret-free.
func TestReconcileBrief_RES5_Golden(t *testing.T) {
	r := reconcileFixtureReport()
	got, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	checkGolden(t, "central_report_apply_cr2.golden", got)

	// Decode and assert the reconcile object's exact key set + types.
	var m map[string]any
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}
	rec, ok := m["reconcile"].(map[string]any)
	if !ok {
		t.Fatalf("apply report missing reconcile object; got %T", m["reconcile"])
	}
	wantKeys := []string{"policy_rev", "applied_rev", "per_rec", "violations", "converged", "from_cache", "eff_current", "eff_desired", "delta", "formula"}
	for _, k := range wantKeys {
		if _, ok := rec[k]; !ok {
			t.Errorf("reconcile missing key %q", k)
		}
	}
	for k := range rec {
		if !contains(wantKeys, k) {
			t.Errorf("reconcile has unexpected key %q (RES-5 shape is fixed)", k)
		}
	}
	// Types: converged/from_cache bool, eff_* / delta number, formula string.
	if _, ok := rec["converged"].(bool); !ok {
		t.Errorf("converged is not a bool: %T", rec["converged"])
	}
	if _, ok := rec["delta"].(float64); !ok {
		t.Errorf("delta is not a number: %T", rec["delta"])
	}
	if _, ok := rec["formula"].(string); !ok {
		t.Errorf("formula is not a string: %T", rec["formula"])
	}

	// VAL-POLICY-021: per_rec entry shape.
	perRec := rec["per_rec"].([]any)
	if len(perRec) != 4 {
		t.Fatalf("per_rec len = %d, want 4", len(perRec))
	}
	first := perRec[0].(map[string]any)
	recWantKeys := []string{"id", "state", "known", "detected", "compliant", "pending_restart"} // err omitempty on this entry
	for _, k := range recWantKeys {
		if _, ok := first[k]; !ok {
			t.Errorf("per_rec[0] missing key %q", k)
		}
	}
	// state is the typed enum's string form; the phantom `desired` string field
	// must NOT exist.
	if s, ok := first["state"].(string); !ok || s != string(StateRequired) {
		t.Errorf("per_rec[0].state = %v (%T), want %q", first["state"], first["state"], StateRequired)
	}
	if _, bad := first["desired"]; bad {
		t.Errorf("per_rec must NOT carry the phantom string `desired` field")
	}
	if _, ok := first["known"].(bool); !ok {
		t.Errorf("per_rec.known is not a bool: %T", first["known"])
	}
	if _, ok := first["detected"].(bool); !ok {
		t.Errorf("per_rec.detected is not a bool: %T", first["detected"])
	}
	// err is omitempty: absent on the compliant entry, present on the erroring one.
	if _, ok := first["err"]; ok {
		t.Errorf("per_rec[0] (no error) must omit `err`")
	}
	if _, ok := perRec[1].(map[string]any)["err"]; !ok {
		t.Errorf("per_rec[1] (errored) must carry `err`")
	}

	// VAL-POLICY-022: violation shape + secret-free.
	viols := rec["violations"].([]any)
	if len(viols) != 1 {
		t.Fatalf("violations len = %d, want 1", len(viols))
	}
	v0 := viols[0].(map[string]any)
	if _, ok := v0["kind"]; !ok {
		t.Errorf("violation missing `kind`")
	}
	detail, _ := v0["detail"].(string)
	for _, secret := range []string{"https://", "http://", "git@", "://", "ssh://"} {
		if strings.Contains(detail, secret) {
			t.Errorf("violation.detail must be secret-free (no raw remote URL); found %q in %q", secret, detail)
		}
	}
}

// VAL-POLICY-022 (no-violation half): the violations block is omitted entirely
// when there is no violation.
func TestReconcileBrief_NoViolation_OmitsBlock(t *testing.T) {
	r := reconcileFixtureReport()
	r.Reconcile.Violations = nil
	got, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(got, &m); err != nil {
		t.Fatal(err)
	}
	rec := m["reconcile"].(map[string]any)
	if _, ok := rec["violations"]; ok {
		t.Errorf("no-violation report must omit the `violations` block; got %v", rec["violations"])
	}
}

// VAL-POLICY-024: `locks` is parsed and echoed verbatim into the report as org
// intent; exactly one policy source is loaded (single policy in → single report
// out) and NO org⊕dev-local merge runs (SEAM-POLICY-MERGE is deferred). We assert
// the echo and the single-source builder signature (BuildCentralReport takes one
// Policy — there is no Merge on the apply path).
func TestPolicyMeta_Locks_EchoedNoMerge(t *testing.T) {
	pol := v1FixturePolicy()
	pol.Version = 2
	pol.Locks = []string{"cship", "plan-arbitrage"}
	r := BuildCentralReport(pol, "p", sampleSnapshot(), fixedReportTime)
	if len(r.Policy.Locks) != 2 || r.Policy.Locks[0] != "cship" || r.Policy.Locks[1] != "plan-arbitrage" {
		t.Fatalf("locks not echoed verbatim: %v", r.Policy.Locks)
	}
	got, _ := r.JSON()
	if !hasNestedKey(t, got, "policy", "locks") {
		t.Errorf("report missing policy.locks:\n%s", got)
	}
	// A policy without locks omits the key (omitempty) — proves it is not a
	// synthesized/merged default.
	noLocks := v1FixturePolicy()
	r2 := BuildCentralReport(noLocks, "p", sampleSnapshot(), fixedReportTime)
	g2, _ := r2.JSON()
	if hasNestedKey(t, g2, "policy", "locks") {
		t.Errorf("a policy with no locks must omit policy.locks")
	}
}

// VAL-POLICY-023 is covered in policy_v2_report_test.go (headless-surface fixture).

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

// cr2 report gzipped size stays comfortably under the RES-6 256 KB body cap.
// A realistic fleet report (many tools + a full reconcile brief) is ~5–15 KB
// gzipped; the hard invariant is ≤ 256 KB.
func TestCentralReport_GzipUnderCap(t *testing.T) {
	const cap256 = 256 * 1024
	// Build a large-but-realistic report: a full apply brief with many recs.
	r := reconcileFixtureReport()
	var manyRecs []RecOutcome
	var manyTools []ToolCompliance
	for i := 0; i < 400; i++ {
		id := "rec-" + itoa(i)
		manyRecs = append(manyRecs, RecOutcome{ID: id, State: StateRequired, Known: true, Detected: i%2 == 0, Compliant: i%2 == 0})
		manyTools = append(manyTools, ToolCompliance{ID: id, Title: "Recommendation " + itoa(i), Category: "method", Desired: true, Present: i%2 == 0, Compliant: i%2 == 0, Known: true})
	}
	r.Reconcile.PerRec = append(r.Reconcile.PerRec, manyRecs...)
	r.Tools = append(r.Tools, manyTools...)

	raw, err := r.JSON()
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) > cap256 {
		t.Fatalf("uncompressed report %d bytes exceeds 256 KB cap", len(raw))
	}
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	gz := buf.Len()
	if gz > cap256 {
		t.Fatalf("gzipped report %d bytes exceeds 256 KB cap", gz)
	}
	t.Logf("cr2 report (400 recs): raw=%d bytes, gzip=%d bytes (cap=%d)", len(raw), gz, cap256)
}

// itoa is a tiny allocation-light int→string for test ids.
func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	var b [12]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}
