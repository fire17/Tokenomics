package main

// Tests for `tokenomics apply` (VAL-APPLY-001..016): the headless reconcile CLI.
//
// Every case drives the REAL CLI entrypoint run() (via captureRun, defined in
// headless_test.go) so the exit-code precedence, flag parsing, human/JSON
// rendering, and the from-cache / sensitivity / pending-restart wiring are proven
// through the same surface an operator invokes — not by calling runApply's
// internals directly.
//
// Detection state (catalog presence, git remote, auth mode) and the Phase-1
// executor are made deterministic via the apply-path injection seams
// (applyAssemble / applySources / applyExecutor in headless.go). Per the
// validator note, the Phase-1 executor is a NoopExecutor (read/report only), so a
// DRIFTED fixture stays exit 4 forever; the exit-0 "converged" cases therefore
// use an ALREADY-CONVERGED fixture (observed state already == desired), never an
// expectation that Noop converges drift.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"tokenomics/internal/core/applyplan"
	"tokenomics/internal/core/detect"
	"tokenomics/internal/core/snapshot"
	"tokenomics/internal/wire"
)

// ---------------------------------------------------------------------------
// Fixtures and seam-injection helpers.
// ---------------------------------------------------------------------------

// catEntry is a minimal catalog entry with a controlled presence bit.
func catEntry(id string, present bool) snapshot.CatalogEntry {
	return snapshot.CatalogEntry{ID: id, Title: id, Category: "test", Present: present}
}

// applyFixtureSnapshot builds a snapshot whose catalog carries exactly the given
// tools, so the apply diff is deterministic regardless of what is installed on
// the test machine (avoids depending on PATH-detected tools like cship).
func applyFixtureSnapshot(entries ...snapshot.CatalogEntry) snapshot.Snapshot {
	return snapshot.Snapshot{
		SchemaVersion: "1",
		System:        snapshot.SystemInfo{ToolVersion: "test"},
		Catalog:       entries,
	}
}

// injectApplySnapshot overrides the apply-path snapshot seam for one test.
func injectApplySnapshot(t *testing.T, snap snapshot.Snapshot) {
	t.Helper()
	prev := applyAssemble
	applyAssemble = func(string, *os.File) (snapshot.Snapshot, int, bool) { return snap, 0, true }
	t.Cleanup(func() { applyAssemble = prev })
}

// injectApplySources overrides the sensitivity-classifier sources seam.
func injectApplySources(t *testing.T, fn func() detect.Sources) {
	t.Helper()
	prev := applySources
	applySources = fn
	t.Cleanup(func() { applySources = prev })
}

// injectApplyExecutor overrides the Phase-1 executor factory seam.
func injectApplyExecutor(t *testing.T, fn func(failFast bool) applyplan.Executor) {
	t.Helper()
	prev := applyExecutor
	applyExecutor = fn
	t.Cleanup(func() { applyExecutor = prev })
}

// writePolicy writes a policy file under a fresh temp dir and returns its path.
func writePolicy(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "tokenomic_choices.yml")
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// writeDesiredCache writes an agent-cached desired.json at the exact path the
// --from-cache path reads — the single shared enterpriseDesiredCachePath
// (<config>/agent/desired.json), so writer and reader can never diverge (B1).
func writeDesiredCache(t *testing.T, ds wire.DesiredState) {
	t.Helper()
	path, err := enterpriseDesiredCachePath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(ds)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// sensitiveStubSources returns detect.Sources that classify the working repo as
// sensitive (a non-whitelisted git remote) on a personal (oauth) auth mode — the
// exit-6 fixture. When gitRuns is non-nil it counts `git` invocations so a test
// can prove the git probe never fires (VAL-APPLY-016).
func sensitiveStubSources(gitRuns *int) detect.Sources {
	return detect.Sources{
		Home: filepath.Join(os.TempDir(), "apply-test-no-such-home"),
		Run: func(ctx context.Context, name string, args ...string) (string, error) {
			if name == "git" && gitRuns != nil {
				*gitRuns++
			}
			return "origin\tgit@github.com:acme/private-secret.git (fetch)\n" +
				"origin\tgit@github.com:acme/private-secret.git (push)\n", nil
		},
		Keychain:   func(service string) (bool, error) { return true, nil }, // Claude keychain present ⇒ oauth (personal)
		Getenv:     func(key string) string { return "" },
		FileExists: func(path string) bool { return false },
		ReadFile:   func(path string) ([]byte, error) { return nil, os.ErrNotExist },
		LookPath:   func(name string) (string, bool) { return "", false },
	}
}

// ---------------------------------------------------------------------------
// JSON assertion helpers over the emitted policy.CentralReport.
// ---------------------------------------------------------------------------

func parseReconcile(t *testing.T, out string) map[string]any {
	t.Helper()
	var r map[string]any
	if err := json.Unmarshal([]byte(out), &r); err != nil {
		t.Fatalf("stdout not valid JSON: %v\n%s", err, out)
	}
	rec, ok := r["reconcile"].(map[string]any)
	if !ok {
		t.Fatalf("report missing reconcile block: %s", out)
	}
	return rec
}

func findPerRec(t *testing.T, rec map[string]any, id string) map[string]any {
	t.Helper()
	perRec, ok := rec["per_rec"].([]any)
	if !ok {
		t.Fatalf("reconcile missing per_rec array: %v", rec)
	}
	for _, e := range perRec {
		m := e.(map[string]any)
		if m["id"] == id {
			return m
		}
	}
	t.Fatalf("per_rec has no entry for %q: %v", id, perRec)
	return nil
}

// ---------------------------------------------------------------------------
// VAL-APPLY-001 — exit 0 when fully converged.
// ---------------------------------------------------------------------------

func TestApply_ConvergedExit0(t *testing.T) {
	hermeticHome(t)
	// ALREADY-CONVERGED fixture: toolA is required AND already present, so the
	// plan is a single noop (Actionable==0) — not a drift Noop is expected to fix.
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", true)))
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: required\n")

	code, out, errOut := captureRun(t, "apply", "--policy", pol, "--json")
	if code != 0 {
		t.Fatalf("converged apply exit=%d want 0; stderr=%s", code, errOut)
	}
	if rec := parseReconcile(t, out); rec["converged"] != true {
		t.Errorf("reconcile.converged=%v want true", rec["converged"])
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-002 — exit 4 on residual drift.
// ---------------------------------------------------------------------------

func TestApply_DriftExit4(t *testing.T) {
	hermeticHome(t)
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", false)))
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: required\n")

	code, out, _ := captureRun(t, "apply", "--policy", pol, "--json")
	if code != 4 {
		t.Fatalf("drift apply exit=%d want 4", code)
	}
	if rec := parseReconcile(t, out); rec["converged"] != false {
		t.Errorf("reconcile.converged=%v want false", rec["converged"])
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-003 + VAL-APPLY-014 — --from-cache converged exits 5 with
// from_cache:true, consuming an UNSIGNED desired.json without any verification.
// ---------------------------------------------------------------------------

func TestApply_FromCacheConvergedExit5AndUnsigned(t *testing.T) {
	hermeticHome(t)
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", false)))
	// An UNSIGNED cache (Sig empty): apply must consume it without verifying a
	// signature — the ed25519 verify step is an upstream agent seam (VAL-APPLY-014).
	// desired:false ⇒ optional ⇒ always compliant ⇒ converged against any presence.
	writeDesiredCache(t, wire.DesiredState{
		SchemaVersion: "ds1", ConfigID: "cfg", Rev: "r1", Version: 1,
		Policy:      wire.Policy{Version: 2, Tools: []wire.ToolPolicy{{ID: "toolA", Desired: boolPtr(false)}}},
		Sensitivity: wire.SensitivityPolicy{DefaultSensitive: false},
	})

	code, out, errOut := captureRun(t, "apply", "--from-cache", "--json")
	if code != 5 {
		t.Fatalf("from-cache converged exit=%d want 5; stderr=%s", code, errOut)
	}
	rec := parseReconcile(t, out)
	if rec["from_cache"] != true {
		t.Errorf("reconcile.from_cache=%v want true", rec["from_cache"])
	}
	if rec["converged"] != true {
		t.Errorf("reconcile.converged=%v want true", rec["converged"])
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-004 — exit 3 on an unresolvable / invalid / unsupported-version
// policy, before any execution.
// ---------------------------------------------------------------------------

func TestApply_UnresolvableOrInvalidExit3(t *testing.T) {
	hermeticHome(t)
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", false)))

	// (a) no policy and no cache → resolution failure → exit 3.
	t.Chdir(t.TempDir()) // cwd has no tokenomic_choices.yml
	if code, _, _ := captureRun(t, "apply"); code != 3 {
		t.Fatalf("no-policy/no-cache apply exit=%d want 3", code)
	}

	// (b) malformed YAML → parse failure → exit 3.
	bad := writePolicy(t, "version: 2\ntools: [oops-unterminated\n")
	if code, _, _ := captureRun(t, "apply", "--policy", bad); code != 3 {
		t.Fatalf("malformed policy apply exit=%d want 3", code)
	}

	// (c) unsupported version → rejected before execution → exit 3. toolA is in
	// the catalog so the ONLY fault is the version (isolates the version check).
	badver := writePolicy(t, "version: 99\ntools:\n  - id: toolA\n    state: required\n")
	if code, _, _ := captureRun(t, "apply", "--policy", badver); code != 3 {
		t.Fatalf("unsupported-version apply exit=%d want 3", code)
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-005 — an unreadable policy file is exit 3, not 1.
// ---------------------------------------------------------------------------

func TestApply_UnreadablePolicyExit3(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses chmod 000; unreadable-file case not exercisable")
	}
	hermeticHome(t)
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: required\n")
	if err := os.Chmod(pol, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(pol, 0o644) })

	code, _, _ := captureRun(t, "apply", "--policy", pol)
	if code != 3 {
		t.Fatalf("unreadable policy apply exit=%d want 3 (policy-resolution wins over I/O 1)", code)
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-006 — exit 6 on a sensitivity violation, with the violation entry.
// ---------------------------------------------------------------------------

const sensitivityPolicyYAML = `version: 2
tools:
  - id: toolA
    state: optional
sensitivity:
  default_sensitive: true
  non_sensitive_repos: []
  required_auth_for_sensitive:
    - api
`

func TestApply_SensitivityViolationExit6(t *testing.T) {
	hermeticHome(t)
	// toolA optional+present ⇒ no drift; the ONLY fault is the sensitivity gate.
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", true)))
	injectApplySources(t, func() detect.Sources { return sensitiveStubSources(nil) })
	pol := writePolicy(t, sensitivityPolicyYAML)

	code, out, _ := captureRun(t, "apply", "--policy", pol, "--json")
	if code != 6 {
		t.Fatalf("sensitivity violation apply exit=%d want 6", code)
	}
	rec := parseReconcile(t, out)
	viols, ok := rec["violations"].([]any)
	if !ok || len(viols) == 0 {
		t.Fatalf("expected reconcile.violations[], got %v", rec["violations"])
	}
	v0 := viols[0].(map[string]any)
	if v0["kind"] != "sensitive-work-on-personal-auth" {
		t.Errorf("violation.kind=%v want sensitive-work-on-personal-auth", v0["kind"])
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-007 — --policy and --from-cache together is exit 2, before any I/O.
// ---------------------------------------------------------------------------

func TestApply_BothPolicyAndFromCacheExit2(t *testing.T) {
	hermeticHome(t)
	// The path is deliberately bogus: if it were read, resolution would exit 3.
	// Getting exit 2 proves the mutual-exclusion check fires before any file I/O.
	code, _, _ := captureRun(t, "apply", "--policy", "/no/such/policy.yml", "--from-cache")
	if code != 2 {
		t.Fatalf("--policy + --from-cache apply exit=%d want 2", code)
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-008 — exit-code precedence 2 > 1 > 3 > 6 > 4 > 5 > 0.
// ---------------------------------------------------------------------------

const driftPlusSensitivityYAML = `version: 2
tools:
  - id: toolA
    state: required
sensitivity:
  default_sensitive: true
  non_sensitive_repos: []
  required_auth_for_sensitive:
    - api
`

func TestApply_PrecedenceViolationMasksDrift(t *testing.T) {
	hermeticHome(t)
	// toolA required+ABSENT ⇒ drift (4); non-whitelisted sensitive repo ⇒ violation
	// (6). Both apply concurrently; 6 must mask 4.
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", false)))
	injectApplySources(t, func() detect.Sources { return sensitiveStubSources(nil) })
	pol := writePolicy(t, driftPlusSensitivityYAML)

	code, out, _ := captureRun(t, "apply", "--policy", pol, "--json")
	if code != 6 {
		t.Fatalf("violation+drift apply exit=%d want 6 (6 masks 4)", code)
	}
	// The drift is genuinely present alongside the masking violation.
	if rec := parseReconcile(t, out); rec["converged"] != false {
		t.Errorf("expected concurrent drift (converged=false), got %v", rec["converged"])
	}
}

func TestApply_PrecedenceBadFlagMasksAll(t *testing.T) {
	hermeticHome(t)
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", false)))
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: required\n")

	// A bad flag on an otherwise-drifting machine is a usage error (2) that masks
	// the drift (4).
	code, _, _ := captureRun(t, "apply", "--policy", pol, "--bogus")
	if code != 2 {
		t.Fatalf("bad-flag apply exit=%d want 2 (masks drift)", code)
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-009 — shipped report/policy keep their 0/1/2 exit contract verbatim.
// ---------------------------------------------------------------------------

func TestApply_ShippedReportPolicyExitContract(t *testing.T) {
	hermeticHome(t)
	// `policy` with a missing file stays exit 1 — NOT the new apply-only exit 3.
	if code, _, _ := captureRun(t, "policy", "--policy", filepath.Join(t.TempDir(), "nope.yml")); code != 1 {
		t.Fatalf("policy (missing file) exit=%d want 1 (unchanged)", code)
	}
	// `report` stays exit 0.
	if code, _, errOut := captureRun(t, "report", "--json"); code != 0 {
		t.Fatalf("report exit=%d want 0; stderr=%s", code, errOut)
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-010 — --dry-run emits the Plan and executes nothing.
// ---------------------------------------------------------------------------

// recordingExecutor counts Apply invocations to prove dry-run never executes.
type recordingExecutor struct{ applyCalls *int }

func (e *recordingExecutor) Apply(ctx context.Context, p applyplan.PlanResult) applyplan.ApplyResult {
	*e.applyCalls++
	per := make([]applyplan.StepOutcome, 0, len(p.Steps))
	for _, s := range p.Steps {
		per = append(per, applyplan.StepOutcome{RecID: s.RecID, Skipped: true})
	}
	return applyplan.ApplyResult{Per: per}
}

func TestApply_DryRunEmitsPlanExecutesNothing(t *testing.T) {
	hermeticHome(t)
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", false)))
	applyCalls := 0
	injectApplyExecutor(t, func(failFast bool) applyplan.Executor {
		return &recordingExecutor{applyCalls: &applyCalls}
	})
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: required\n")

	code, out, _ := captureRun(t, "apply", "--policy", pol, "--dry-run", "--json")
	// dry-run on a drifting fixture reports drift (exit 4) but executes nothing.
	if code != 4 {
		t.Fatalf("dry-run apply exit=%d want 4", code)
	}
	if applyCalls != 0 {
		t.Fatalf("executor invoked %d times during --dry-run; want 0 (no execution)", applyCalls)
	}
	var d map[string]any
	if err := json.Unmarshal([]byte(out), &d); err != nil {
		t.Fatalf("dry-run --json not valid JSON: %v\n%s", err, out)
	}
	plan, ok := d["plan"].(map[string]any)
	if !ok {
		t.Fatalf("dry-run --json missing plan: %s", out)
	}
	if steps, _ := plan["steps"].([]any); len(steps) == 0 {
		t.Fatalf("dry-run plan has no steps: %s", out)
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-011 — human and JSON diff rendering.
// ---------------------------------------------------------------------------

func TestApply_RendersHumanAndJSONDiff(t *testing.T) {
	hermeticHome(t)
	// toolA required+absent ⇒ ensure; toolB optional+present ⇒ noop.
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", false), catEntry("toolB", true)))
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: required\n  - id: toolB\n    state: optional\n")

	// Human form: `+ ensure <id>` / `= noop <id>`.
	_, humanOut, _ := captureRun(t, "apply", "--policy", pol)
	if !strings.Contains(humanOut, "+ ensure toolA") {
		t.Errorf("human diff missing `+ ensure toolA`:\n%s", humanOut)
	}
	if !strings.Contains(humanOut, "= noop toolB") {
		t.Errorf("human diff missing `= noop toolB`:\n%s", humanOut)
	}

	// JSON form: the applyplan.Plan (via --dry-run --json).
	_, jsonOut, _ := captureRun(t, "apply", "--policy", pol, "--dry-run", "--json")
	var d map[string]any
	if err := json.Unmarshal([]byte(jsonOut), &d); err != nil {
		t.Fatalf("--json plan not valid JSON: %v\n%s", err, jsonOut)
	}
	plan := d["plan"].(map[string]any)
	steps := plan["steps"].([]any)
	byID := map[string]string{}
	for _, s := range steps {
		m := s.(map[string]any)
		byID[m["rec_id"].(string)] = m["action"].(string)
	}
	if byID["toolA"] != "ensure" {
		t.Errorf("plan toolA action=%q want ensure", byID["toolA"])
	}
	if byID["toolB"] != "noop" {
		t.Errorf("plan toolB action=%q want noop", byID["toolB"])
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-012 — --pending-restart-ok flips a pending_restart outcome to
// compliant (exit 0), while the report still records PendingRestart:true.
// ---------------------------------------------------------------------------

// pendingRestartExecutor emits a PendingRestart outcome for one rec.
type pendingRestartExecutor struct{ recID string }

func (e *pendingRestartExecutor) Apply(ctx context.Context, p applyplan.PlanResult) applyplan.ApplyResult {
	per := make([]applyplan.StepOutcome, 0, len(p.Steps))
	for _, s := range p.Steps {
		o := applyplan.StepOutcome{RecID: s.RecID}
		if s.RecID == e.recID {
			o.PendingRestart = true
		} else {
			o.Skipped = true
		}
		per = append(per, o)
	}
	return applyplan.ApplyResult{Per: per}
}

func TestApply_PendingRestartOK(t *testing.T) {
	hermeticHome(t)
	// toolA required AND present, but the executor reports it pending a restart ⇒
	// not-yet-compliant (Verdict: present && !pendingRestart).
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", true)))
	injectApplyExecutor(t, func(failFast bool) applyplan.Executor {
		return &pendingRestartExecutor{recID: "toolA"}
	})
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: required\n")

	// Without the flag: pending_restart counts as drift ⇒ exit 4.
	code, out, _ := captureRun(t, "apply", "--policy", pol, "--json")
	if code != 4 {
		t.Fatalf("pending-restart without flag exit=%d want 4", code)
	}
	if pr := findPerRec(t, parseReconcile(t, out), "toolA"); pr["pending_restart"] != true {
		t.Errorf("without flag: per_rec[toolA].pending_restart=%v want true", pr["pending_restart"])
	}

	// With the flag: treated as compliant ⇒ exit 0, but PendingRestart:true persists.
	code2, out2, _ := captureRun(t, "apply", "--policy", pol, "--json", "--pending-restart-ok")
	if code2 != 0 {
		t.Fatalf("pending-restart with flag exit=%d want 0", code2)
	}
	if pr := findPerRec(t, parseReconcile(t, out2), "toolA"); pr["pending_restart"] != true {
		t.Errorf("with flag: per_rec[toolA].pending_restart=%v want true (must persist)", pr["pending_restart"])
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-013 — --fail-fast aborts the batch; default continues on error.
// ---------------------------------------------------------------------------

// batchExecutor fails every actionable step. In fail-fast mode it aborts after
// the first failure; otherwise it processes every step (continue-on-error). It
// records which recs it processed so the two modes are distinguishable.
type batchExecutor struct {
	failFast  bool
	processed *[]string
}

func (e *batchExecutor) Apply(ctx context.Context, p applyplan.PlanResult) applyplan.ApplyResult {
	per := make([]applyplan.StepOutcome, 0, len(p.Steps))
	for _, s := range p.Steps {
		if s.Action == applyplan.ActionNoop {
			per = append(per, applyplan.StepOutcome{RecID: s.RecID, Skipped: true})
			continue
		}
		*e.processed = append(*e.processed, s.RecID)
		per = append(per, applyplan.StepOutcome{RecID: s.RecID, Failed: true, Err: "simulated failure"})
		if e.failFast {
			break // abort the batch on the first failing step
		}
	}
	return applyplan.ApplyResult{Per: per}
}

func TestApply_FailFastVsContinueOnError(t *testing.T) {
	hermeticHome(t)
	// Two required-absent tools ⇒ two actionable ensure steps.
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", false), catEntry("toolB", false)))
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: required\n  - id: toolB\n    state: required\n")

	// Default: continue-on-error ⇒ every step is processed (factory sees failFast=false).
	var defProcessed []string
	var defFailFast bool
	injectApplyExecutor(t, func(failFast bool) applyplan.Executor {
		defFailFast = failFast
		return &batchExecutor{failFast: failFast, processed: &defProcessed}
	})
	captureRun(t, "apply", "--policy", pol, "--json")
	if defFailFast {
		t.Fatalf("default run: factory received failFast=true, want false")
	}
	if len(defProcessed) != 2 {
		t.Fatalf("default (continue-on-error) processed %v; want both steps", defProcessed)
	}

	// --fail-fast: abort after the first failing step (factory sees failFast=true).
	var ffProcessed []string
	var ffFailFast bool
	injectApplyExecutor(t, func(failFast bool) applyplan.Executor {
		ffFailFast = failFast
		return &batchExecutor{failFast: failFast, processed: &ffProcessed}
	})
	captureRun(t, "apply", "--policy", pol, "--json", "--fail-fast")
	if !ffFailFast {
		t.Fatalf("--fail-fast run: factory received failFast=false, want true")
	}
	if len(ffProcessed) != 1 {
		t.Fatalf("--fail-fast processed %v; want exactly the first step", ffProcessed)
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-015 — forbidden-present is drift with an enforcement-deferred note
// and NO removal action (the default NoopExecutor mutates nothing).
// ---------------------------------------------------------------------------

func TestApply_ForbiddenPresentIsDrift(t *testing.T) {
	hermeticHome(t)
	// v2 forbidden tool that IS present. No executor injection ⇒ the real Phase-1
	// NoopExecutor runs, so nothing is removed.
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", true)))
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: forbidden\n")

	code, out, _ := captureRun(t, "apply", "--policy", pol, "--json")
	if code != 4 {
		t.Fatalf("forbidden-present apply exit=%d want 4", code)
	}
	pr := findPerRec(t, parseReconcile(t, out), "toolA")
	if pr["compliant"] != false {
		t.Errorf("forbidden-present per_rec[toolA].compliant=%v want false", pr["compliant"])
	}
	note, _ := pr["err"].(string)
	if !strings.Contains(note, "enforcement") || !strings.Contains(note, "deferred") {
		t.Errorf("forbidden-present err note=%q want an enforcement-deferred note", note)
	}
	// The tool is still present after apply (Noop removed nothing).
	if pr["detected"] != true {
		t.Errorf("forbidden tool should still be detected (present) after apply; got detected=%v", pr["detected"])
	}
}

// ---------------------------------------------------------------------------
// VAL-APPLY-016 — a nil sensitivity block disables the classifier and the git
// probe entirely (opt-in via policy).
// ---------------------------------------------------------------------------

func TestApply_NilSensitivityNoGitProbe(t *testing.T) {
	hermeticHome(t)
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", false)))
	sourcesCalled := false
	gitRuns := 0
	injectApplySources(t, func() detect.Sources {
		sourcesCalled = true
		return sensitiveStubSources(&gitRuns)
	})
	// No `sensitivity:` block ⇒ the classifier is disabled.
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: optional\n")

	code, _, _ := captureRun(t, "apply", "--policy", pol, "--json")
	if code == 6 {
		t.Fatalf("nil sensitivity must never yield exit 6")
	}
	if sourcesCalled {
		t.Errorf("applySources() was called with a nil sensitivity block; the classifier must be disabled")
	}
	if gitRuns != 0 {
		t.Errorf("git remote probed %d times with nil sensitivity; want 0", gitRuns)
	}
}
