package main

// Tests for the real Phase-2 apply executor (mission-002 GAP-001): scriptExecutor
// in apply_exec.go, plus the `--execute` opt-in wiring in runApply.
//
// The executor is exercised directly (hand-built applyplan.PlanResult) rather than
// through the CLI, because the shipped catalog ships NO Setup scripts — driving
// `--execute` end-to-end would never reach a pinned-script path. The gate the
// executor enforces (Step.SetupHash == ToolPolicy.Pin) is identical regardless of
// where SetupHash was computed, so a hand-set hash faithfully proves it.
//
// Every test isolates the per-machine apply.lock into a fresh temp dir via
// XDG_CONFIG_HOME (safeio.ConfigPath honors it), so the flock single-flight is
// scoped to the test and never touches the developer's real config dir.

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tokenomics/internal/core/applyplan"
	"tokenomics/internal/core/policy"
	"tokenomics/internal/core/snapshot"
)

// isolateApplyLock points safeio's config dir (where apply.lock lands) at a fresh
// temp dir for the duration of one test.
func isolateApplyLock(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
}

// pinnedEnsureStep builds an ensure Step carrying a single-harness Setup whose
// Install runs script, plus the arbitrary content-hash the executor's pin gate
// checks against. The gate compares equality only, so any stable token works as
// the "content hash"; using it verbatim as the policy Pin models an approved plan.
func pinnedEnsureStep(recID, hash, script string) applyplan.Step {
	return applyplan.Step{
		RecID:     recID,
		Action:    applyplan.ActionEnsure,
		Setup:     map[string]snapshot.HarnessSetup{"claude": {Install: script}},
		SetupHash: hash,
	}
}

// policyWithPins builds a resolved policy pinning recID→hash for each pair.
func policyWithPins(pairs ...[2]string) policy.Policy {
	tools := make([]policy.ToolPolicy, 0, len(pairs))
	for _, p := range pairs {
		tools = append(tools, policy.ToolPolicy{ID: p[0], Pin: p[1]})
	}
	return policy.Policy{Tools: tools}
}

// touchScript returns a /bin/sh snippet that creates path (the execution sentinel).
func touchScript(path string) string { return "touch " + path }

func mustExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("expected sentinel %s to exist (script ran): %v", path, err)
	}
}

func mustNotExist(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Stat(path); err == nil {
		t.Fatalf("sentinel %s exists but the script must NOT have run", path)
	}
}

func outcomeByID(res applyplan.ApplyResult, id string) (applyplan.StepOutcome, bool) {
	for _, o := range res.Per {
		if o.RecID == id {
			return o, true
		}
	}
	return applyplan.StepOutcome{}, false
}

// ---------------------------------------------------------------------------
// Pin gate: an unpinned or hash-mismatched Setup is REFUSED, never evaluated.
// ---------------------------------------------------------------------------

func TestScriptExecutor_PinMismatchRefuses(t *testing.T) {
	cases := []struct {
		name string
		pins policy.Policy // policy the executor is built from
	}{
		{"unpinned", policyWithPins()},                              // no pin for toolA at all
		{"wrong-hash", policyWithPins([2]string{"toolA", "other"})}, // pin != step hash
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateApplyLock(t)
			sentinel := filepath.Join(t.TempDir(), "ran")
			step := pinnedEnsureStep("toolA", "approved-hash", touchScript(sentinel))
			e := newScriptExecutor(tc.pins, false)
			res := e.Apply(context.Background(), applyplan.PlanResult{Steps: []applyplan.Step{step}})

			o, _ := outcomeByID(res, "toolA")
			if !o.Failed || o.Reason != "pin-mismatch" {
				t.Fatalf("outcome = %+v; want Failed reason pin-mismatch", o)
			}
			// Refusal means NO evaluation: the sentinel must not exist. (The outcome
			// is Failed, not Skipped, so Mutated() is conservatively true — a fail-safe
			// re-detect; the authoritative "nothing ran" proof is the absent sentinel.)
			mustNotExist(t, sentinel)
		})
	}
}

// ---------------------------------------------------------------------------
// Pinned match: the Setup scripts actually run (sentinel created), outcome
// installed, and Mutated() flips true (forcing the caller's re-detect).
// ---------------------------------------------------------------------------

func TestScriptExecutor_PinnedMatchExecutes(t *testing.T) {
	isolateApplyLock(t)
	sentinel := filepath.Join(t.TempDir(), "ran")
	step := pinnedEnsureStep("toolA", "approved-hash", touchScript(sentinel))
	e := newScriptExecutor(policyWithPins([2]string{"toolA", "approved-hash"}), false)

	res := e.Apply(context.Background(), applyplan.PlanResult{Steps: []applyplan.Step{step}})

	o, _ := outcomeByID(res, "toolA")
	if o.Failed || o.Skipped || o.Reason != "installed" {
		t.Fatalf("outcome = %+v; want reason installed, not failed/skipped", o)
	}
	mustExist(t, sentinel)
	if !res.Mutated() {
		t.Errorf("an executed step must report Mutated()==true")
	}
}

// ---------------------------------------------------------------------------
// An ensure step with no Setup scripts is a non-failing skip (no-setup).
// ---------------------------------------------------------------------------

func TestScriptExecutor_NoSetupSkips(t *testing.T) {
	isolateApplyLock(t)
	step := applyplan.Step{RecID: "toolA", Action: applyplan.ActionEnsure} // no Setup
	e := newScriptExecutor(policyWithPins([2]string{"toolA", "irrelevant"}), false)

	res := e.Apply(context.Background(), applyplan.PlanResult{Steps: []applyplan.Step{step}})

	o, _ := outcomeByID(res, "toolA")
	if !o.Skipped || o.Reason != "no-setup" {
		t.Fatalf("outcome = %+v; want Skipped reason no-setup", o)
	}
	if res.Mutated() {
		t.Errorf("a no-setup skip must not report Mutated()")
	}
}

// ---------------------------------------------------------------------------
// A forbid step mutates nothing (removal is out of scope): deferred skip.
// ---------------------------------------------------------------------------

func TestScriptExecutor_ForbidDeferredSkips(t *testing.T) {
	isolateApplyLock(t)
	step := applyplan.Step{RecID: "toolA", Action: applyplan.ActionForbid}
	e := newScriptExecutor(policyWithPins(), false)

	res := e.Apply(context.Background(), applyplan.PlanResult{Steps: []applyplan.Step{step}})

	o, _ := outcomeByID(res, "toolA")
	if !o.Skipped || o.Reason != "forbid-enforcement-deferred" {
		t.Fatalf("outcome = %+v; want Skipped reason forbid-enforcement-deferred", o)
	}
}

// ---------------------------------------------------------------------------
// --fail-fast aborts the batch on the first failing step; the remainder are
// reported skipped (aborted-fail-fast) and are never executed.
// ---------------------------------------------------------------------------

func TestScriptExecutor_FailFastAbortsRemainder(t *testing.T) {
	isolateApplyLock(t)
	sentinel := filepath.Join(t.TempDir(), "second-ran")
	// toolA: pinned but its script exits 1 (fails). toolB: pinned, would touch a
	// sentinel — but fail-fast must abort before it runs. RecID order is preserved
	// by the plan (already sorted); Apply walks Steps in order.
	stepA := pinnedEnsureStep("toolA", "hashA", "exit 1")
	stepB := pinnedEnsureStep("toolB", "hashB", touchScript(sentinel))
	e := newScriptExecutor(policyWithPins([2]string{"toolA", "hashA"}, [2]string{"toolB", "hashB"}), true)

	res := e.Apply(context.Background(), applyplan.PlanResult{Steps: []applyplan.Step{stepA, stepB}})

	a, _ := outcomeByID(res, "toolA")
	if !a.Failed || a.Reason != "setup-failed" {
		t.Fatalf("toolA outcome = %+v; want Failed reason setup-failed", a)
	}
	b, _ := outcomeByID(res, "toolB")
	if !b.Skipped || b.Reason != "aborted-fail-fast" {
		t.Fatalf("toolB outcome = %+v; want Skipped reason aborted-fail-fast", b)
	}
	mustNotExist(t, sentinel) // the aborted step never ran
}

// ---------------------------------------------------------------------------
// Lock contention: while apply.lock is held, a second executor skips EVERY
// step (apply-already-running) and mutates nothing.
// ---------------------------------------------------------------------------

func TestScriptExecutor_LockContentionSkipsAll(t *testing.T) {
	isolateApplyLock(t)
	// Hold the lock as a concurrent apply would.
	release, held, err := acquireApplyLock()
	if err != nil || !held {
		t.Fatalf("failed to pre-acquire apply lock: held=%v err=%v", held, err)
	}
	defer release()

	sentinel := filepath.Join(t.TempDir(), "ran")
	step := pinnedEnsureStep("toolA", "hashA", touchScript(sentinel))
	e := newScriptExecutor(policyWithPins([2]string{"toolA", "hashA"}), false)

	res := e.Apply(context.Background(), applyplan.PlanResult{Steps: []applyplan.Step{step}})

	o, _ := outcomeByID(res, "toolA")
	if !o.Skipped || o.Reason != "apply-already-running" {
		t.Fatalf("outcome = %+v; want Skipped reason apply-already-running", o)
	}
	mustNotExist(t, sentinel) // contended apply mutated nothing
	if res.Mutated() {
		t.Errorf("a fully-skipped contended apply must not report Mutated()")
	}
}

// ---------------------------------------------------------------------------
// Timeout: a step whose script outlives e.timeout fails with a secret-free
// "timeout" error and does not complete its side effect.
// ---------------------------------------------------------------------------

func TestScriptExecutor_TimeoutFails(t *testing.T) {
	isolateApplyLock(t)
	sentinel := filepath.Join(t.TempDir(), "late")
	// Sleep past the tiny timeout, THEN touch — the touch must never land.
	step := pinnedEnsureStep("toolA", "hashA", "sleep 5; touch "+sentinel)
	e := newScriptExecutor(policyWithPins([2]string{"toolA", "hashA"}), false)
	e.timeout = 100 * time.Millisecond // override the 120s production bound

	res := e.Apply(context.Background(), applyplan.PlanResult{Steps: []applyplan.Step{step}})

	o, _ := outcomeByID(res, "toolA")
	if !o.Failed || o.Reason != "setup-failed" || o.Err != "timeout" {
		t.Fatalf("outcome = %+v; want Failed reason setup-failed err timeout", o)
	}
	mustNotExist(t, sentinel)
}

// ---------------------------------------------------------------------------
// Error strings are secret-free: no script body, path, or captured output ever
// appears in Reason/Err (VAL-SAFETY-001). Proven across the pin, exec-fail, and
// timeout paths with a sentinel secret embedded in the script body and path.
// ---------------------------------------------------------------------------

func TestScriptExecutor_ErrorsAreSecretFree(t *testing.T) {
	isolateApplyLock(t)
	const secret = "sk-ant-SUPERSECRET-DO-NOT-LEAK"
	// The script body echoes and fails; the sentinel path embeds the secret too.
	secretPath := filepath.Join(t.TempDir(), secret)
	failScript := "echo " + secret + " >&2; " + touchScript(secretPath) + "; exit 7"

	checks := []struct {
		name  string
		pins  policy.Policy
		step  applyplan.Step
		timeo time.Duration
	}{
		{
			name: "pin-mismatch",
			pins: policyWithPins(), // unpinned ⇒ refused
			step: pinnedEnsureStep("toolA", "h", failScript),
		},
		{
			name: "setup-failed",
			pins: policyWithPins([2]string{"toolA", "h"}),
			step: pinnedEnsureStep("toolA", "h", failScript),
		},
		{
			name:  "timeout",
			pins:  policyWithPins([2]string{"toolA", "h"}),
			step:  pinnedEnsureStep("toolA", "h", "echo "+secret+"; sleep 5"),
			timeo: 100 * time.Millisecond,
		},
	}
	for _, c := range checks {
		t.Run(c.name, func(t *testing.T) {
			e := newScriptExecutor(c.pins, false)
			if c.timeo > 0 {
				e.timeout = c.timeo
			}
			res := e.Apply(context.Background(), applyplan.PlanResult{Steps: []applyplan.Step{c.step}})
			o, _ := outcomeByID(res, "toolA")
			for _, s := range []string{o.Reason, o.Err} {
				if strings.Contains(s, secret) {
					t.Errorf("leaked secret in %q", s)
				}
				if strings.Contains(s, "touch") || strings.Contains(s, "echo") || strings.Contains(s, "sleep") {
					t.Errorf("leaked script body in %q", s)
				}
				if strings.Contains(s, t.TempDir()) {
					t.Errorf("leaked filesystem path in %q", s)
				}
			}
		})
	}
}

// ---------------------------------------------------------------------------
// Wiring: `--dry-run` and `--execute` together are a usage error (exit 2),
// before any execution.
// ---------------------------------------------------------------------------

func TestApply_DryRunPlusExecuteUsageError(t *testing.T) {
	hermeticHome(t)
	injectApplySnapshot(t, applyFixtureSnapshot(catEntry("toolA", false)))
	pol := writePolicy(t, "version: 2\ntools:\n  - id: toolA\n    state: required\n")

	code, _, errOut := captureRun(t, "apply", "--policy", pol, "--dry-run", "--execute")
	if code != 2 {
		t.Fatalf("--dry-run + --execute exit=%d want 2; stderr=%s", code, errOut)
	}
	if !strings.Contains(errOut, "mutually exclusive") {
		t.Errorf("stderr = %q; want a mutual-exclusion message", errOut)
	}
}

// Compile-time guard mirroring apply_exec.go's, kept in the test package so a
// refactor that breaks the seam fails the build here too.
var _ applyplan.Executor = (*scriptExecutor)(nil)
